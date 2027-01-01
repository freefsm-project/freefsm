package database

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type sessionInventoryResult struct {
	value, inventory, filtered bool
	err                        error
}

func (r sessionInventoryResult) Scan(dest ...any) error {
	*dest[0].(*bool) = r.value
	if len(dest) == 3 {
		*dest[1].(*bool) = r.inventory
		*dest[2].(*bool) = r.filtered
	}
	return r.err
}

type sessionInventoryTx struct {
	pgx.Tx
	results []sessionInventoryResult
	calls   []string
	sources [][]string
}

type sessionSourceRows struct {
	pgx.Rows
	facts []string
}

func (r *sessionSourceRows) Close()     {}
func (r *sessionSourceRows) Err() error { return nil }
func (r *sessionSourceRows) Next() bool { return len(r.facts) > 0 }
func (r *sessionSourceRows) Scan(dest ...any) error {
	*dest[0].(*string) = r.facts[0]
	r.facts = r.facts[1:]
	return nil
}

func (tx *sessionInventoryTx) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	tx.calls = append(tx.calls, sql)
	rows := &sessionSourceRows{facts: tx.sources[0]}
	tx.sources = tx.sources[1:]
	return rows, nil
}

func (tx *sessionInventoryTx) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	tx.calls = append(tx.calls, sql)
	result := tx.results[0]
	tx.results = tx.results[1:]
	return result
}

func (tx *sessionInventoryTx) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	tx.calls = append(tx.calls, sql)
	return pgconn.CommandTag{}, nil
}

func TestSessionInventoryPreflight(t *testing.T) {
	unavailable := errors.New("unavailable")
	pending := sessionInventoryResult{value: true, inventory: true}
	for _, tc := range []struct {
		name    string
		results []sessionInventoryResult
		want    error
	}{
		{"not applicable", []sessionInventoryResult{{}}, nil},
		{"inventory absent", []sessionInventoryResult{{value: true}}, nil},
		{"hidden source before inventory creation", []sessionInventoryResult{{value: true, filtered: true}}, errSessionInventoryVisibility},
		{"pending compatible", []sessionInventoryResult{pending, {}}, nil},
		{"pending conflict", []sessionInventoryResult{pending, {value: true}}, errSessionInventoryConflict},
		{"unknown checkpoint", []sessionInventoryResult{{err: unavailable}}, unavailable},
		{"unreadable history", []sessionInventoryResult{pending, {err: unavailable}}, unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := &sessionInventoryTx{results: tc.results}
			err := preflightSessionInventory(context.Background(), tx)
			if !errors.Is(err, tc.want) || len(tx.results) != 0 {
				t.Fatalf("preflight = %v, want %v; %d unused results", err, tc.want, len(tx.results))
			}
		})
	}
}

func TestSessionInventoryCaptureVerifiesStoredEvidenceUnderLock(t *testing.T) {
	tx := &sessionInventoryTx{results: []sessionInventoryResult{{value: true}}, sources: [][]string{{"[1,17,null,null]"}, {"[1,17,null,null]"}}}
	if _, err := captureSessionInventory(context.Background(), tx); !errors.Is(err, errSessionInventoryConflict) {
		t.Fatalf("accepted inconsistent inventory: %v", err)
	}
	if len(tx.calls) != 5 || !strings.Contains(tx.calls[0], "SET LOCAL row_security = off") ||
		!strings.Contains(tx.calls[0], "LOCK TABLE sessions IN ACCESS EXCLUSIVE MODE") ||
		!strings.Contains(tx.calls[0], "LOCK TABLE session_upgrade_inventory IN ACCESS EXCLUSIVE MODE") ||
		!strings.Contains(tx.calls[1], "ORDER BY id") || tx.calls[1] != tx.calls[3] ||
		!strings.Contains(tx.calls[2], "INSERT INTO session_upgrade_inventory") ||
		!strings.Contains(tx.calls[4], "LEFT JOIN session_upgrade_inventory") ||
		strings.Contains(strings.ToUpper(strings.Join(tx.calls, "\n")), "CREATE TEMP") {
		t.Fatalf("expected lock, capture and verification in order: %v", tx.calls)
	}
}

func TestSessionInventoryRejectsChangedSourceAtCheckpoint(t *testing.T) {
	ctx := context.Background()
	original := []string{"[1,17,null,null]", "[2,23,null,null]"}
	for _, changed := range [][]string{original[:1], {original[0], "[2,24,null,null]"}} {
		tx := &sessionInventoryTx{results: []sessionInventoryResult{{}}, sources: [][]string{original, original, changed}}
		expected, err := captureSessionInventory(ctx, tx)
		if err != nil {
			t.Fatal(err)
		}
		if err := verifySessionInventory(ctx, tx, expected); !errors.Is(err, errSessionInventoryConflict) {
			t.Fatalf("accepted changed source: %v", err)
		}
	}
}
