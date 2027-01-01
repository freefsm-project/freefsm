package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestMigrationFileErrorRedaction(t *testing.T) {
	const canary = "PRIVATE_SOURCE_CANARY"
	pathErr := &os.PathError{Op: "open", Path: "/synthetic/" + canary + ".bin", Err: os.ErrPermission}
	dbErr := &pgconn.PgError{Code: "42501", Message: canary, Detail: canary}
	engine := engineFailure(FailureFileReferences, "recorded file size differs from upload")
	if safeMigrationFileError(nil) != nil {
		t.Fatal("successful verification failed")
	}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"path", pathErr, ""},
		{"database", dbErr, ""},
		{"unknown", errors.New(canary), ""},
		{"wrapped cancellation", fmt.Errorf("%s: %w", canary, context.Canceled), context.Canceled.Error()},
		{"joined deadline", errors.Join(pathErr, context.DeadlineExceeded), context.DeadlineExceeded.Error()},
		{"wrapped engine", fmt.Errorf("%s: %w", canary, engine), engine.Error()},
		{"engine", engine, engine.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := safeMigrationFileError(tc.err)
			logged := fmt.Errorf("pre-migration upload verification: %w", got)
			if strings.Contains(logged.Error(), canary) || got.Error() == "" {
				t.Fatal("unsafe or empty startup diagnostic")
			}
			if tc.want != "" && got.Error() != tc.want {
				t.Fatal("lost safe verification reason")
			}
			if !errors.Is(logged, tc.err) {
				t.Fatal("lost underlying error")
			}
		})
	}
	var pgErr *pgconn.PgError
	if !errors.As(safeMigrationFileError(dbErr), &pgErr) || pgErr.Code != "42501" {
		t.Fatal("lost PostgreSQL privilege failure")
	}
	if sanitizedCause(safeMigrationFileError(engine)).Category != FailureFileReferences {
		t.Fatal("lost File reference category")
	}
}

func TestReconcileFileReference(t *testing.T) {
	const root = "/synthetic/uploads"
	const path = root + "/history/a.bin"
	size, zero := int64(3), int64(0)
	digest := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	other, empty := strings.Repeat("0", 64), ""
	files := map[string]payload{
		"history/a.bin": {Name: "history/a.bin", Size: size, SHA256: digest},
		"a.bin":         {Name: "a.bin", Size: size, SHA256: other},
	}
	for _, tc := range []struct {
		name string
		ref  fileReference
		ok   bool
	}{
		{"recorded facts match", fileReference{path, &size, &digest}, true},
		{"legacy unknown digest", fileReference{path, &size, nil}, true},
		{"only digest recorded", fileReference{path, nil, &digest}, true},
		{"path only", fileReference{path, nil, nil}, true},
		{"recorded zero is known", fileReference{path, &zero, nil}, false},
		{"digest cannot override size", fileReference{path, &zero, &digest}, false},
		{"same size different bytes", fileReference{path, &size, &other}, false},
		{"digest without size differs", fileReference{path, nil, &other}, false},
		{"empty digest is recorded", fileReference{path, &size, &empty}, false},
		{"missing legacy file", fileReference{path: root + "/missing"}, false},
		{"outside root", fileReference{path: root + "/../a.bin"}, false},
		{"missing directory traversal", fileReference{path: root + "/missing/../a.bin"}, false},
		{"regular file traversal", fileReference{path: root + "/a.bin/../history/a.bin"}, false},
		{"outside then back", fileReference{path: root + "/../uploads/a.bin"}, false},
		{"directory suffix", fileReference{path: path + "/"}, false},
		{"dot suffix", fileReference{path: path + "/."}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.ref.reconcile(root, files)
			if tc.ok {
				if err != nil || got != (pathMapping{path, "history/a.bin"}) {
					t.Fatalf("mapping = %+v, err = %v", got, err)
				}
				return
			}
			if err == nil || sanitizedCause(err).Category != FailureFileReferences {
				t.Fatalf("expected file reference failure, got %v", err)
			}
			if strings.Contains(err.Error(), tc.ref.path) || strings.Contains(err.Error(), other) {
				t.Fatal("diagnostic disclosed file metadata")
			}
		})
	}
}

func TestReconcileHistoricalAndRebasedPaths(t *testing.T) {
	root, err := filepath.Abs("uploads")
	if err != nil {
		t.Fatal(err)
	}
	const rel = "history/a..bin"
	files := map[string]payload{rel: {Name: rel}}
	for _, path := range []string{"uploads/" + rel, "./uploads/" + rel, root + "/./" + rel, filepath.Join(root, rel)} {
		got, err := (fileReference{path: path}).reconcile(root, files)
		if err != nil || got != (pathMapping{Original: path, Relative: rel}) {
			t.Fatalf("historical or rebased mapping = %+v, err = %v", got, err)
		}
	}
}
