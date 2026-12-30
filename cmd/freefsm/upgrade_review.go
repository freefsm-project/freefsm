package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

var errUpgradeInput = errors.New("supply one complete upgrade review JSON object on private stdin")

type upgradeInput struct {
	Email, Password, Snapshot, Name, Reason string
	UserID                                  int64 `json:"user_id"`
	RoleID                                  int64 `json:"role_id"`
	JobID                                   int64 `json:"job_id"`
	Grants                                  []authorization.Grant
	Source, Plan                            json.RawMessage
}

var upgradeActionFields = map[string][]string{
	"review":           {},
	"save-role":        {"snapshot", "role_id", "name", "grants"},
	"approve-user":     {"snapshot", "user_id", "role_id"},
	"cutover":          {"snapshot"},
	"dispatch-review":  {"job_id"},
	"approve-dispatch": {"job_id", "source", "plan", "reason"},
}

func readUpgradeInput(action string, input io.Reader) (upgradeInput, error) {
	var in upgradeInput
	fields, known := upgradeActionFields[action]
	if !known {
		return in, errUpgradeInput
	}
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil || len(data) > limit || !utf8.Valid(data) || !json.Valid(data) {
		return in, errUpgradeInput
	}
	// Reject duplicate keys before encoding/json or jsonb can silently
	// substitute one decision for another. Keep source numbers lossless.
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	keys, ok := reviewKeys(decoder, 0, action == "save-role")
	if !ok || !keys["email"] || !keys["password"] || len(keys) != len(fields)+2 {
		return in, errUpgradeInput
	}
	for _, field := range fields {
		if !keys[field] {
			return in, errUpgradeInput
		}
	}
	decoder = json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&in) != nil || in.Email == "" || in.Password == "" {
		return upgradeInput{}, errUpgradeInput
	}
	if action == "save-role" && (in.RoleID < 0 || strings.TrimSpace(in.Name) == "" || in.Grants == nil) ||
		action == "approve-user" && (in.UserID <= 0 || in.RoleID <= 0) ||
		keys["snapshot"] && in.Snapshot == "" || keys["job_id"] && in.JobID <= 0 ||
		action == "approve-dispatch" && (strings.TrimSpace(in.Reason) == "" || in.Source[0] != '{' || in.Plan[0] != '{') {
		return upgradeInput{}, errUpgradeInput
	}
	return in, nil
}

func reviewKeys(d *json.Decoder, depth int, role bool) (map[string]bool, bool) {
	t, err := d.Token()
	if err != nil || depth > 128 || (t == nil && depth <= 1) {
		return nil, false
	}
	if t != json.Delim('{') && t != json.Delim('[') {
		return nil, true
	}
	keys := map[string]bool{}
	for d.More() {
		var key string
		if t == json.Delim('{') {
			token, err := d.Token()
			key, _ = token.(string)
			if err != nil || keys[key] || (role && depth > 0 && key != "permission" && key != "scope") {
				return nil, false
			}
			keys[key] = true
		}
		// Explicit nulls are meaningful inside dispatch source and plan.
		if _, ok := reviewKeys(d, depth+1, role); !ok {
			return nil, false
		}
	}
	_, err = d.Token()
	return keys, err == nil
}

func checkUpgradeCheckpoint(ctx context.Context, db *database.DB) error {
	files, err := fs.Glob(database.MigrationFS(), "*.up.sql")
	stop := slices.Index(files, "076_job_dispatch.up.sql")
	if err != nil || stop <= 0 {
		return errors.New("missing dispatch migration")
	}
	want := files[:stop]
	for i := range want {
		want[i] = strings.TrimSuffix(want[i], ".up.sql")
	}
	var exact bool
	err = db.Pool.QueryRow(ctx, `SELECT ARRAY(SELECT name::text FROM schema_migrations ORDER BY name COLLATE "C")=$1::text[]
		AND (SELECT NOT fresh_install FROM authorization_state)`, want).Scan(&exact)
	if err != nil || !exact {
		return errors.New("upgrade review requires the exact legacy checkpoint before 076_job_dispatch")
	}
	return nil
}

func authenticateUpgradeReviewer(ctx context.Context, s *authorization.Service, email, password string) (context.Context, authorization.Actor, error) {
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, stdlib.OpenDBFromPool(s.Pool))))
	defer client.Close()
	return s.AuthenticateMaintenance(ctx, services.NewUserService(client), email, password)
}

func runUpgradeReview(ctx context.Context, db *database.DB, action string, input *os.File, output io.Writer) error {
	info, err := input.Stat()
	if err != nil || (!info.Mode().IsRegular() && info.Mode()&os.ModeNamedPipe == 0) || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return errors.New("supply upgrade review on stdin through a same-user owner-only pipe or regular file")
	}
	in, err := readUpgradeInput(action, input)
	if err != nil {
		return err
	}
	if err := checkUpgradeCheckpoint(ctx, db); err != nil {
		return err
	}
	s := authorization.New(db.Pool)
	ctx, a, err := authenticateUpgradeReviewer(ctx, s, in.Email, in.Password)
	if err != nil {
		return authorization.ErrForbidden
	}
	var result any = struct{}{}
	switch action {
	case "review":
		var review authorization.Review
		review, err = s.Review(ctx, a)
		if err == nil && review.Ready {
			return authorization.ErrConflict
		}
		result = review
	case "save-role":
		err = s.SavePendingRole(ctx, a, in.RoleID, in.Name, in.Grants, in.Snapshot)
	case "approve-user":
		err = s.ApproveUser(ctx, a, in.UserID, in.RoleID, in.Snapshot)
	case "cutover":
		err = s.Cutover(ctx, a, in.Snapshot)
	case "dispatch-review", "approve-dispatch":
		err = s.WithinActor(ctx, a, func(tx pgx.Tx, p authorization.Principal) error {
			if !p.Protected {
				return authorization.ErrForbidden
			}
			if action == "approve-dispatch" {
				return database.RecordDispatchApproval(ctx, tx, p.UserID, in.JobID, in.Source, in.Plan, in.Reason)
			}
			var source json.RawMessage
			if err := tx.QueryRow(ctx, `SELECT jsonb_build_object('job',to_jsonb(j),'assignments',
				coalesce((SELECT jsonb_agg(to_jsonb(a) ORDER BY a.id) FROM job_assignments a WHERE a.job_id=j.id),'[]'))
				FROM jobs j WHERE j.id=$1 AND j.company_id=$2`, in.JobID, p.CompanyID).Scan(&source); err != nil {
				return err
			}
			result = map[string]any{"job_id": in.JobID, "source": source}
			return nil
		})
	default:
		return errUpgradeInput
	}
	if err != nil {
		for _, safe := range []error{authorization.ErrForbidden, authorization.ErrConflict, authorization.ErrPending, authorization.ErrNotFound} {
			if errors.Is(err, safe) {
				return safe
			}
		}
		return errors.New("upgrade review failed; check the current inventory and submitted decision")
	}
	return json.NewEncoder(output).Encode(result)
}
