package database

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

type authorizationGrantQuery func(string, ...any) pgx.Row

func (q authorizationGrantQuery) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	return q(sql, args...)
}

type authorizationGrantRow func(...any) error

func (r authorizationGrantRow) Scan(dest ...any) error { return r(dest...) }

func TestInstalledAuthorizationGrantDecisions(t *testing.T) {
	for _, tc := range []struct {
		name, want string
	}{
		{"before expansion", ""},
		{"valid", ""},
		{"unreadable ledger", "ledger"},
		{"unreadable grants", "read access"},
		{"filtered", "unfiltered"},
		{"trigger", "authorization_new_permission"},
		{"identity", "Role ID 1"},
		{"grants", "broadest scope"},
		{"arbiter", "authorization_protected_grant_action"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checked := false
			q := authorizationGrantQuery(func(sql string, args ...any) pgx.Row {
				return authorizationGrantRow(func(dest ...any) error {
					if strings.Contains(sql, "055_authorization_expansion") {
						if tc.name == "unreadable ledger" {
							return errors.New("private ledger details")
						}
						*dest[0].(*bool) = tc.name != "before expansion"
						return nil
					}
					checked = true
					if len(args) != 1 || !strings.Contains(args[0].(string), "VALUES(1,NEW.permission,NEW.scope)") {
						t.Fatal("missing shipped grant function body")
					}
					if tc.name == "unreadable grants" {
						return errors.New("private permission details")
					}
					for i, failure := range []string{"filtered", "trigger", "identity", "grants", "arbiter"} {
						*dest[i].(*bool) = tc.name != failure
					}
					return nil
				})
			})
			err := checkInstalledAuthorizationGrants(context.Background(), q)
			if checked != (tc.name != "before expansion" && tc.name != "unreadable ledger") {
				t.Fatalf("unexpected catalog check: %v", checked)
			}
			if (err == nil) != (tc.want == "") || err != nil && (!strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private")) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestAuthorizationPermissionBody(t *testing.T) {
	body, err := authorizationPermissionBody()
	if err != nil || !strings.HasPrefix(body, "\nBEGIN\n") || !strings.HasSuffix(body, "\nEND ") ||
		!strings.Contains(body, "VALUES(1,NEW.permission,NEW.scope)") || strings.Contains(body, "$$") {
		t.Fatalf("expected only the complete 055 grant function body: %v", err)
	}
}
