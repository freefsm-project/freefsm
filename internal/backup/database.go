package backup

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/emailpolicy"
	"github.com/jackc/pgx/v5"
)

func (m *Manager) connect(ctx context.Context) (*pgx.Conn, error) {
	return m.connectAs(ctx, "")
}

func (m *Manager) connectAs(ctx context.Context, application string) (*pgx.Conn, error) {
	c, e := pgx.ParseConfig(m.cfg.DSN)
	if e != nil {
		return nil, e
	}
	c.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	if application != "" {
		c.RuntimeParams["application_name"] = application
	}
	return pgx.ConnectConfig(ctx, c)
}

// Credentials travel in the child environment, never argv or returned diagnostics.
func (m *Manager) command(ctx context.Context, tool string, out io.Writer, args ...string) error {
	c, e := pgx.ParseConfig(m.cfg.DSN)
	if e != nil {
		return e
	}
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = os.Environ()
	cmd.Env = append(cmd.Env, "LC_ALL=C")
	cmd.Env = append(cmd.Env, "PGHOST="+c.Host, "PGPORT="+strconv.Itoa(int(c.Port)), "PGUSER="+c.User, "PGPASSWORD="+c.Password, "PGDATABASE="+c.Database)
	// Preserve libpq TLS/connection options from the original connection string.
	if tool == "pg_dump" || slices.Contains(args, "--exit-on-error") {
		u, err := url.Parse(m.cfg.DSN)
		if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
			return engineFailure(FailureDatabaseConnection, "backup DSN must be a PostgreSQL URL")
		}
		u.User = url.User(c.User)
		q := u.Query()
		q.Del("password")
		if tool == "pg_restore" {
			q.Set("application_name", restoreApplicationName)
		}
		u.RawQuery = q.Encode()
		cmd.Args = append(cmd.Args, "--dbname="+u.String())
	}
	output := &observedWriter{writer: &boundedWriter{w: out, remaining: maxBytes}}
	cmd.Stdout = output
	stderr := &stderrSignals{}
	cmd.Stderr = stderr
	if e = m.runTool(ctx, cmd); e != nil {
		diagnostic := commandDiagnostic(tool, e, stderr)
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), diagnostic)
		}
		if output.err != nil {
			return errors.Join(output.err, diagnostic)
		}
		return diagnostic
	}
	return nil
}

type observedWriter struct {
	writer io.Writer
	err    error
}

func (w *observedWriter) Write(p []byte) (int, error) {
	n, e := w.writer.Write(p)
	if e != nil && w.err == nil {
		w.err = e
	}
	return n, e
}
func (m *Manager) preflight(ctx context.Context) error {
	c, e := m.connect(ctx)
	if e != nil {
		return classified(FailureDatabaseConnection, e)
	}
	defer c.Close(ctx)
	var version int
	var allowed bool
	if e = c.QueryRow(ctx, `SELECT current_setting('server_version_num')::int, has_database_privilege(current_database(),'CREATE') AND has_schema_privilege('public','CREATE') AND pg_has_role((SELECT nspowner FROM pg_namespace WHERE nspname='public'),'USAGE')`).Scan(&version, &allowed); e != nil {
		return e
	}
	if !allowed {
		return engineFailure(FailureDatabasePrivileges, "application role must own public and have database CREATE privilege (CREATEDB is not needed)")
	}
	var extraSchemas, extensions, largeObjects bool
	if e = c.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_namespace WHERE nspname NOT IN ('public','information_schema') AND nspname NOT LIKE 'pg_%'), EXISTS(SELECT 1 FROM pg_extension WHERE extname <> 'plpgsql'), EXISTS(SELECT 1 FROM pg_largeobject_metadata)`).Scan(&extraSchemas, &extensions, &largeObjects); e != nil {
		return e
	}
	if extraSchemas {
		return engineFailure(FailureDatabaseExtraSchemas, "additional non-system schemas are present")
	}
	if extensions {
		return engineFailure(FailureDatabaseExtensions, "extensions other than plpgsql are present")
	}
	if largeObjects {
		return engineFailure(FailureDatabaseLargeObjects, "PostgreSQL large objects are present")
	}
	var databaseBytes int64
	if e = c.QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&databaseBytes); e != nil {
		return e
	}
	files, e := inventory(ctx, m.cfg.UploadDir)
	if e != nil {
		return e
	}
	var fileBytes int64
	for _, v := range files {
		fileBytes += v.Size
	}
	if e = space(m.root, 3*databaseBytes+2*fileBytes); e != nil {
		return e
	}
	for _, tool := range []string{"pg_dump", "pg_restore"} {
		cmd := exec.CommandContext(ctx, tool, "--version")
		var output strings.Builder
		cmd.Stdout = &boundedWriter{w: &output, remaining: 4096}
		e := m.runTool(ctx, cmd)
		if e != nil {
			return classified(FailureToolUnavailable, commandDiagnostic(tool, e, &stderrSignals{}))
		}
		re := regexp.MustCompile(`\b(\d+)\.`)
		v := re.FindStringSubmatch(output.String())
		if len(v) != 2 || v[1] != strconv.Itoa(version/10000) {
			return engineFailure(FailureToolCompatibility, "PostgreSQL tools must match server major version")
		}
	}
	return space(m.root, 256<<20)
}
func (m *Manager) dump(ctx context.Context, dir string) error {
	f, e := os.OpenFile(filepath.Join(dir, "database.dump"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	e = m.command(ctx, "pg_dump", f, "--format=custom", "--compress=0", "--schema=public", "--no-owner", "--no-acl")
	if e == nil {
		e = f.Sync()
	}
	return errors.Join(e, f.Close())
}
func (m *Manager) render(ctx context.Context, dump, section, target string) error {
	f, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	var output io.Writer = f
	if section != "data" {
		output = &boundedWriter{w: f, remaining: maxManifest}
	}
	e = m.command(ctx, "pg_restore", output, "--no-owner", "--no-acl", "--section="+section, "--file=-", dump)
	if e == nil {
		e = f.Sync()
	}
	return errors.Join(e, f.Close())
}
func schemaHash(paths ...string) (string, error) {
	h := sha256.New()
	for _, p := range paths {
		f, e := os.Open(p)
		if e != nil {
			return "", e
		}
		s := bufio.NewScanner(f)
		s.Buffer(make([]byte, 65536), 16<<20)
		for s.Scan() {
			line := s.Text()
			if strings.HasPrefix(line, "--") || strings.HasPrefix(line, `\restrict `) || strings.HasPrefix(line, `\unrestrict `) || strings.TrimSpace(line) == "" {
				continue
			}
			_, _ = io.WriteString(h, line+"\n")
		}
		e = errors.Join(s.Err(), f.Close())
		if e != nil {
			return "", e
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
func (m *Manager) prepare(ctx context.Context, dir string) (string, error) {
	for _, s := range []string{"pre-data", "data", "post-data"} {
		if e := m.render(ctx, filepath.Join(dir, "database.dump"), s, filepath.Join(dir, s+".sql")); e != nil {
			return "", e
		}
	}
	return schemaHash(filepath.Join(dir, "pre-data.sql"), filepath.Join(dir, "post-data.sql"))
}

const sqlIdentifier = `(?:[a-z_][a-z_0-9]*|"[a-z_][a-z_0-9]*")`

var copyPattern = regexp.MustCompile(`^COPY public\.(` + sqlIdentifier + `) \((` + sqlIdentifier + `(?:, ` + sqlIdentifier + `)*)\) FROM stdin;$`)
var sequencePattern = regexp.MustCompile(`^SELECT pg_catalog\.setval\('public\.([a-z_][a-z_0-9]*)', (-?[0-9]+), (true|false)\);$`)
var restrictPattern = regexp.MustCompile(`^\\(?:un)?restrict [a-zA-Z0-9]+$`)
var settings = map[string]bool{
	"SET statement_timeout = 0;": true, "SET lock_timeout = 0;": true, "SET idle_in_transaction_session_timeout = 0;": true, "SET transaction_timeout = 0;": true, "SET client_encoding = 'UTF8';": true, "SET standard_conforming_strings = on;": true, "SELECT pg_catalog.set_config('search_path', '', false);": true, "SET check_function_bodies = false;": true, "SET xmloption = content;": true, "SET client_min_messages = warning;": true, "SET row_security = off;": true,
}

// Data SQL is never executed. Only exact COPY headers and numeric sequence
// assignments are interpreted; pgx sends COPY bytes through the wire protocol.
func importData(ctx context.Context, c *pgx.Conn, p string) error {
	return readData(ctx, c, p, nil, nil)
}

type payloadReview struct {
	capture         bool
	paths           map[string]bool
	credentials     []string
	credentialBytes int
	omitInventory   bool
	remaining       map[string]int
	restored        func(id, credential string) error
}

func readData(ctx context.Context, c *pgx.Conn, p string, review *payloadReview, digest hash.Hash) error {
	f, e := os.Open(p)
	if e != nil {
		return e
	}
	defer f.Close()
	var input io.Reader = &contextReader{ctx, f}
	if digest != nil {
		input = io.TeeReader(input, digest)
	}
	r := bufio.NewReaderSize(input, 65536)
	tables := map[string]bool{}
	sequences := map[string]bool{}
	for {
		line, e := readLine(r)
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return e
		}
		text := strings.TrimSuffix(line, "\n")
		if text == "" || strings.HasPrefix(text, "--") || settings[text] || restrictPattern.MatchString(text) {
			continue
		}
		if match := copyPattern.FindStringSubmatch(text); match != nil {
			match[1] = strings.Trim(match[1], `"`)
			if tables[match[1]] {
				return engineFailure(FailureArchiveFormat, "duplicate COPY table")
			}
			tables[match[1]] = true
			cr := &copyReader{r: r, pathColumn: -1, idColumn: -1, columns: len(strings.Split(match[2], ", "))}
			if review != nil {
				column := ""
				if match[1] == "files" {
					column = "file_path"
				}
				if match[1] == "company_settings" {
					column = "invoice_logo_path"
				}
				for i, v := range strings.Split(match[2], ", ") {
					if match[1] == "company_settings" && strings.Trim(v, `"`) == "id" && review.restored != nil {
						cr.idColumn = i
					}
					if match[1] == "company_settings" && strings.Trim(v, `"`) == "smtp_password" {
						cr.review = review
						cr.credentialColumn = i
					}
					if column != "" && strings.Trim(v, `"`) == column {
						cr.pathColumn = i
						cr.references = review.paths
					}
				}
			}
			if c == nil {
				_, e = io.Copy(io.Discard, cr)
			} else {
				_, e = c.PgConn().CopyFrom(ctx, cr, text)
			}
			if e != nil {
				return e
			}
			if !cr.done {
				return engineFailure(FailureArchiveFormat, "incomplete COPY")
			}
			continue
		}
		if match := sequencePattern.FindStringSubmatch(text); match != nil {
			if sequences[match[1]] {
				return engineFailure(FailureArchiveFormat, "duplicate sequence assignment")
			}
			sequences[match[1]] = true
			n, e := strconv.ParseInt(match[2], 10, 64)
			if e != nil {
				return e
			}
			if c != nil {
				_, e = c.Exec(ctx, "SELECT pg_catalog.setval($1::regclass,$2,$3)", "public."+match[1], n, match[3] == "true")
				if e != nil {
					return e
				}
			}
			continue
		}
		return engineFailure(FailureArchiveFormat, "database contains unsupported executable data statements")
	}
}
func readLine(r *bufio.Reader) (string, error) {
	var b strings.Builder
	for {
		v, e := r.ReadSlice('\n')
		if b.Len()+len(v) > 16<<20 {
			return "", engineFailure(FailureResourceLimit, "database row exceeds 16 MiB limit")
		}
		b.Write(v)
		if e == bufio.ErrBufferFull {
			continue
		}
		if e == io.EOF && b.Len() > 0 {
			return "", engineFailure(FailureArchiveFormat, "truncated database SQL")
		}
		return b.String(), e
	}
}

type copyReader struct {
	r                *bufio.Reader
	pending          string
	done             bool
	pathColumn       int
	references       map[string]bool
	columns          int
	rowOpen          bool
	fieldIndex       int
	pathValue        strings.Builder
	review           *payloadReview
	credentialColumn int
	credentialValue  credentialField
	idColumn         int
	rowID            strings.Builder
}

func (c *copyReader) Read(p []byte) (int, error) {
	if c.done {
		return 0, io.EOF
	}
	if c.pending == "" {
		fragment, e := c.r.ReadSlice('\n')
		if e != nil && e != bufio.ErrBufferFull {
			return 0, engineFailure(FailureArchiveFormat, "truncated COPY")
		}
		s := string(fragment)
		if !c.rowOpen && s == "\\.\n" {
			c.done = true
			return 0, io.EOF
		}
		for i := 0; i < len(s); i++ {
			ch := s[i]
			if ch == '\t' {
				c.fieldIndex++
				continue
			}
			if ch == '\n' {
				if c.columns > 0 && c.fieldIndex+1 != c.columns {
					return 0, engineFailure(FailureArchiveFormat, "COPY row column count mismatch")
				}
				if c.review != nil {
					if err := c.credentialValue.finish(c.review, c.rowID.String()); err != nil {
						return 0, err
					}
					c.rowID.Reset()
				}
				if c.references != nil {
					v := c.pathValue.String()
					if v != "" && v != `\N` {
						decoded, e := decodeCopyPath(v)
						if e != nil {
							return 0, e
						}
						if !c.references[decoded] {
							return 0, engineFailure(FailureFileReferences, "database file reference missing from manifest")
						}
					}
				}
				c.fieldIndex = 0
				c.pathValue.Reset()
				continue
			}
			if c.references != nil && c.fieldIndex == c.pathColumn {
				if c.pathValue.Len() >= 8192 {
					return 0, engineFailure(FailureResourceLimit, "file path exceeds resource limit")
				}
				c.pathValue.WriteByte(ch)
			}
			if c.review != nil && c.fieldIndex == c.credentialColumn {
				if err := c.credentialValue.add(ch, c.review); err != nil {
					return 0, err
				}
			}
			if c.review != nil && c.fieldIndex == c.idColumn {
				if c.rowID.Len() >= 80 {
					return 0, engineFailure(FailureArchiveFormat, "invalid credential row identifier")
				}
				c.rowID.WriteByte(ch)
			}
		}
		c.rowOpen = e == bufio.ErrBufferFull
		c.pending = s
	}
	n := copy(p, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}

func (review *payloadReview) recordCredential(id, value string) error {
	if review.capture {
		review.credentials = append(review.credentials, value)
		review.credentialBytes += len(value) + 3
		return nil
	}
	if err := verifyProviderCredential(value); err != nil {
		return err
	}
	if review.remaining != nil {
		n := review.remaining[value]
		switch n {
		case 0:
			return engineFailure(FailureArchiveIntegrity, "credential inventory differs from database payload")
		case 1:
			delete(review.remaining, value)
		default:
			review.remaining[value] = n - 1
		}
	}
	if review.restored != nil {
		return review.restored(id, value)
	}
	return nil
}

func (m *Manager) apply(ctx context.Context, trusted, data, reviewedDigest string) error {
	if e := m.advanceGeneration(); e != nil {
		return e
	}
	c, e := m.connectAs(ctx, restoreApplicationName)
	if e != nil {
		return e
	}
	defer c.Close(ctx)
	if _, e = c.Exec(ctx, "DROP SCHEMA IF EXISTS public CASCADE"); e != nil {
		return e
	}
	if e = m.check("database-dropped"); e != nil {
		return e
	}
	// Only locally captured schema is ever supplied to a SQL interpreter.
	for _, section := range []string{"pre-data", "post-data"} {
		if section == "post-data" {
			// Hash the same stream consumed by COPY on this connection. A
			// post-review change fails the restore while rollback is still armed.
			source := filepath.Join(data, "data.sql")
			if reviewedDigest == "" {
				e = importData(ctx, c, source)
			} else {
				h := sha256.New()
				e = readData(ctx, c, source, nil, h)
				if e == nil && fmt.Sprintf("%x", h.Sum(nil)) != reviewedDigest {
					e = engineFailure(FailureArchiveIntegrity, "imported database data differs from review")
				}
			}
			if e != nil {
				return e
			}
		}
		if e = m.command(ctx, "pg_restore", io.Discard, "--exit-on-error", "--single-transaction", "--no-owner", "--no-acl", "--section="+section, filepath.Join(trusted, "database.dump")); e != nil {
			return e
		}
		if e = m.check("database-" + section); e != nil {
			return e
		}
	}
	return nil
}

type fileReference struct {
	path   string
	size   *int64
	digest *string
}

func (r fileReference) reconcile(root string, files map[string]payload) (pathMapping, error) {
	// Abs cleans before resolving. A missing or non-directory component in
	// "missing/../file" must not disappear into a valid inventory entry.
	// Keep historical relative paths, including a leading "./".
	var leaf string
	for part := range strings.SplitSeq(filepath.ToSlash(r.path), "/") {
		if part == ".." {
			return pathMapping{}, engineFailure(FailureFileReferences, "database file reference contains parent traversal")
		}
		leaf = part
	}
	if leaf == "" || leaf == "." {
		return pathMapping{}, engineFailure(FailureFileReferences, "database file reference requires a regular file")
	}
	abs, err := filepath.Abs(r.path)
	if err != nil {
		return pathMapping{}, err
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || !safeRelative(rel) {
		return pathMapping{}, engineFailure(FailureFileReferences, "database references file outside upload root")
	}
	item, ok := files[rel]
	if !ok {
		return pathMapping{}, engineFailure(FailureFileReferences, "database references missing or unsafe file")
	}
	if r.size != nil && *r.size != item.Size {
		return pathMapping{}, engineFailure(FailureFileReferences, "recorded file size differs from upload")
	}
	if r.digest != nil && *r.digest != item.SHA256 {
		return pathMapping{}, engineFailure(FailureFileReferences, "recorded file digest differs from upload")
	}
	return pathMapping{r.path, rel}, nil
}

func (m *Manager) mappings(ctx context.Context, uploads []payload) ([]pathMapping, error) {
	return m.fileMappings(ctx, uploads, true)
}

func (m *Manager) fileMappings(ctx context.Context, uploads []payload, includeLogos bool) ([]pathMapping, error) {
	c, e := m.connect(ctx)
	if e != nil {
		return nil, e
	}
	defer c.Close(ctx)
	return m.readFileMappings(ctx, c, uploads, includeLogos)
}

// Verify the installed generation under exclusive maintenance. Use the same
// dedicated connection after the file cursor closes, never an application pool
// that might still refer to the generation replaced by restore.
func (m *Manager) verifyInstalledData(ctx context.Context, files []payload) error {
	c, err := m.connect(ctx)
	if err != nil {
		return err
	}
	defer c.Close(ctx)
	if _, err := m.readFileMappings(ctx, c, files, true); err != nil {
		return err
	}
	return verifyProtectedGrants(ctx, c)
}

func verifyProtectedGrants(ctx context.Context, c *pgx.Conn) error {
	err := database.CheckRestoredAuthorizationGrants(ctx, c)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return engineFailure(FailureDatabaseApply, "cannot verify protected Administrator grants; review the installed 055 schema, ledger and permissions")
	}
	return nil
}

func (m *Manager) readFileMappings(ctx context.Context, c *pgx.Conn, uploads []payload, includeLogos bool) ([]pathMapping, error) {
	// On this dedicated connection PostgreSQL must error if a policy would
	// filter any referenced table. This setting does not bypass row security.
	if _, e := c.Exec(ctx, `SET row_security = off`); e != nil {
		return nil, e
	}
	// Older schemas predate digests; path-only fixtures also lack file_size.
	// Project each recorded fact independently, preserving SQL NULL as unknown.
	var hasSize, hasDigest, sameTables bool
	if e := c.QueryRow(ctx, `SELECT count(*) FILTER (WHERE attname='file_size') > 0,
		count(*) FILTER (WHERE attname='sha256') > 0,
		'files'::regclass='public.files'::regclass AND
			(NOT $1 OR to_regclass('company_settings')=to_regclass('public.company_settings'))
		FROM pg_attribute WHERE attrelid='public.files'::regclass AND NOT attisdropped`, includeLogos).
		Scan(&hasSize, &hasDigest, &sameTables); e != nil {
		return nil, e
	}
	// Migrations use unqualified names; backup always inventories public.
	if !sameTables {
		return nil, engineFailure(FailureFileReferences, "application file references resolve outside the backup schema")
	}
	size, digest := "NULL::bigint", "NULL::text"
	if hasSize {
		size = "file_size"
	}
	if hasDigest {
		// Bound malformed values without turning them into legacy unknowns.
		digest = "CASE WHEN octet_length(sha256) <> 64 THEN '' ELSE sha256 END"
	}
	query := `SELECT file_path, ` + size + `, ` + digest + ` FROM public.files`
	if includeLogos {
		query += ` UNION ALL SELECT invoice_logo_path, NULL::bigint, NULL::text
			FROM public.company_settings WHERE invoice_logo_path <> ''`
	}
	rows, e := c.Query(ctx, query)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	files := make(map[string]payload, len(uploads))
	for _, item := range uploads {
		files[item.Name] = item
	}
	seen := make(map[string]bool)
	var out []pathMapping
	var metadataBytes int
	for rows.Next() {
		var ref fileReference
		if e = rows.Scan(&ref.path, &ref.size, &ref.digest); e != nil {
			return nil, e
		}
		// Check every File, including removed rows and shared paths, before
		// deduplicating the manifest's path rebase instructions.
		mapping, e := ref.reconcile(m.cfg.UploadDir, files)
		if e != nil {
			return nil, e
		}
		if seen[ref.path] {
			continue
		}
		seen[ref.path] = true
		out = append(out, mapping)
		metadataBytes += len(ref.path) + len(mapping.Relative) + 64
		if metadataBytes > maxManifest/2 {
			return nil, engineFailure(FailureResourceLimit, "file reference metadata exceeds resource limit")
		}
		if len(out) > maxEntries {
			return nil, engineFailure(FailureResourceLimit, "too many file references")
		}
	}
	return out, rows.Err()
}
func (m *Manager) protect(ctx context.Context, paths []pathMapping) error {
	version, e := m.emailPolicyVersion(ctx)
	if e != nil {
		return e
	}
	c, e := m.connectAs(ctx, restoreApplicationName)
	if e != nil {
		return e
	}
	defer c.Close(ctx)
	tx, e := c.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	modern := version == 1
	if modern {
		if e = emailpolicy.Durable(ctx, tx); e != nil {
			return e
		}
		if _, e = emailpolicy.Read(ctx, tx, true); e != nil {
			return e
		}
	}
	if _, e = tx.Exec(ctx, "CREATE TEMP TABLE backup_paths (original text PRIMARY KEY, destination text NOT NULL) ON COMMIT DROP"); e != nil {
		return e
	}
	if _, e = tx.CopyFrom(ctx, pgx.Identifier{"backup_paths"}, []string{"original", "destination"}, pgx.CopyFromSlice(len(paths), func(i int) ([]any, error) {
		return []any{paths[i].Original, filepath.Join(m.cfg.UploadDir, paths[i].Relative)}, nil
	})); e != nil {
		return e
	}
	// A verified restore relocates storage only, including archived Files. The
	// transaction-local guard exception cannot edit any File business metadata.
	if _, e = tx.Exec(ctx, `SELECT set_config('freefsm.backup_path_rebase','allowed',true)`); e != nil {
		return e
	}
	for _, q := range []string{"UPDATE public.files f SET file_path=p.destination FROM backup_paths p WHERE f.file_path=p.original", "UPDATE public.company_settings s SET invoice_logo_path=p.destination FROM backup_paths p WHERE s.invoice_logo_path=p.original"} {
		if _, e = tx.Exec(ctx, q); e != nil {
			return e
		}
	}
	if _, e = tx.Exec(ctx, "UPDATE public.sessions SET expires_at=LEAST(expires_at,NOW()-INTERVAL '1 second'), revoked_at=COALESCE(revoked_at,NOW())"); e != nil {
		return e
	}
	// Older schema fixtures have no session protocol. Every installed v1 schema
	// rotates its epoch atomically with restored-token invalidation.
	if _, e = tx.Exec(ctx, `DO $$ BEGIN IF to_regclass('public.session_instance') IS NOT NULL THEN UPDATE public.session_instance SET epoch=gen_random_uuid(); END IF; END $$`); e != nil {
		return e
	}
	if modern {
		tag, err := tx.Exec(ctx, `UPDATE public.restore_email_policy SET epoch=(SELECT epoch FROM public.session_instance),enabled=false,revision=revision+1,last_enable_operation=NULL WHERE singleton`)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return emailpolicy.ErrUnavailable
		}
	}
	return tx.Commit(ctx)
}

func decodeCopyPath(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i == len(s) {
			return "", engineFailure(FailureFileReferences, "invalid COPY path escape")
		}
		switch s[i] {
		case '\\':
			b.WriteByte('\\')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'v':
			b.WriteByte('\v')
		default:
			return "", engineFailure(FailureFileReferences, "unsupported COPY path escape")
		}
	}
	return b.String(), nil
}

// pg_dump normally emits an envelope literally, but COPY text also allows
// escaped characters and one-to-three octal or one-to-two hex digits.
func decodeCredentialField(raw string) (string, error) {
	value, _, err := decodeCredentialChunk(raw, true)
	return value, err
}

func decodeCredentialChunk(raw string, final bool) (string, int, error) {
	if !strings.Contains(raw, `\`) {
		return raw, len(raw), nil
	}
	var result strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			result.WriteByte(raw[i])
			continue
		}
		if !final && len(raw)-i < 4 {
			return result.String(), i, nil // carry a possible octal/hex escape across the buffer boundary
		}
		i++
		if i == len(raw) {
			return "", 0, engineFailure(FailureArchiveFormat, "invalid credential COPY encoding")
		}
		ch := raw[i]
		switch ch {
		case 'b':
			result.WriteByte('\b')
		case 'f':
			result.WriteByte('\f')
		case 'n':
			result.WriteByte('\n')
		case 'r':
			result.WriteByte('\r')
		case 't':
			result.WriteByte('\t')
		case 'v':
			result.WriteByte('\v')
		default:
			base, limit, start := 8, 3, i
			if ch == 'x' {
				base, limit, start = 16, 2, i+1
			}
			end := start
			for end < len(raw) && end-start < limit {
				if _, err := strconv.ParseUint(raw[end:end+1], base, 8); err != nil {
					break
				}
				end++
			}
			if end == start {
				result.WriteByte(ch)
			} else {
				value, _ := strconv.ParseUint(raw[start:end], base, 16)
				result.WriteByte(byte(value))
				i = end - 1
			}
		}
	}
	return result.String(), len(raw), nil
}

func validatePayload(ctx context.Context, dir string, man *manifest, restored func(string, string) error) (string, error) {
	references := map[string]bool{}
	for _, v := range man.Paths {
		if references[v.Original] {
			return "", engineFailure(FailureFileReferences, "duplicate path mapping")
		}
		references[v.Original] = true
	}
	review := payloadReview{paths: references, restored: restored}
	if man.ProviderCredentials != nil {
		review.remaining = make(map[string]int)
		for _, value := range man.ProviderCredentials {
			review.remaining[value]++
		}
	}
	digest := sha256.New()
	if err := readData(ctx, nil, filepath.Join(dir, "data.sql"), &review, digest); err != nil {
		return "", err
	}
	// Older format-1 archives may omit the credential inventory. Use the
	// authenticated dump as authority in either case, including on recheck.
	if len(review.remaining) != 0 {
		return "", engineFailure(FailureArchiveIntegrity, "credential inventory differs from database payload")
	}
	return fmt.Sprintf("%x", digest.Sum(nil)), nil
}

// Trusted schema is captured independently from the upload while ordinary
// application admissions prevent a concurrent restore changing the database.
func (m *Manager) localSchema(ctx context.Context, dir string) (string, error) {
	ctx, release, e := m.cfg.Control.Enter(ctx)
	if e != nil {
		return "", e
	}
	defer release()
	if e = privateDir(dir); e != nil {
		return "", e
	}
	f, e := os.OpenFile(filepath.Join(dir, "database.dump"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", e
	}
	e = m.command(ctx, "pg_dump", f, "--format=custom", "--schema-only", "--schema=public", "--no-owner", "--no-acl")
	e = errors.Join(e, f.Close())
	if e != nil {
		return "", e
	}
	for _, s := range []string{"pre-data", "post-data"} {
		if e = m.render(ctx, filepath.Join(dir, "database.dump"), s, filepath.Join(dir, s+".sql")); e != nil {
			return "", e
		}
	}
	return schemaHash(filepath.Join(dir, "pre-data.sql"), filepath.Join(dir, "post-data.sql"))
}

func dataStructure(ctx context.Context, p string) (map[string]string, error) {
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	r := bufio.NewReaderSize(&contextReader{ctx, f}, 65536)
	out := map[string]string{}
	for {
		line, e := readLine(r)
		if e == io.EOF {
			return out, nil
		}
		if e != nil {
			return nil, e
		}
		text := strings.TrimSuffix(line, "\n")
		if match := copyPattern.FindStringSubmatch(text); match != nil {
			out["table:"+strings.Trim(match[1], `"`)] = strings.ReplaceAll(match[2], `"`, "")
			if _, e = io.Copy(io.Discard, &copyReader{r: r, pathColumn: -1}); e != nil {
				return nil, e
			}
		} else if match := sequencePattern.FindStringSubmatch(text); match != nil {
			out["sequence:"+match[1]] = ""
		}
	}
}
func (m *Manager) validateStructure(ctx context.Context, dir string) error {
	got, e := dataStructure(ctx, filepath.Join(dir, "data.sql"))
	if e != nil {
		return e
	}
	c, e := m.connect(ctx)
	if e != nil {
		return e
	}
	defer c.Close(ctx)
	rows, e := c.Query(ctx, `SELECT 'table:'||c.relname, string_agg(a.attname, ', ' ORDER BY a.attnum) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped AND a.attgenerated='' WHERE n.nspname='public' AND c.relkind='r' GROUP BY c.oid,c.relname UNION ALL SELECT 'sequence:'||c.relname, '' FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind='S'`)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if e = rows.Scan(&key, &value); e != nil {
			return e
		}
		v, ok := got[key]
		if !ok || v != value {
			return engineFailure(FailureSchemaMismatch, "database data inventory differs from trusted schema")
		}
		delete(got, key)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if len(got) != 0 {
		return engineFailure(FailureSchemaMismatch, "unexpected table or sequence data")
	}
	return nil
}
