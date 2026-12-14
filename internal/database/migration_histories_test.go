package database

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
)

// Verify the embedded inventories against immutable source objects, rather
// than treating a hand-edited gap list as evidence that replay is safe.
func TestMigrationGapInventoryMatchesSources(t *testing.T) {
	files, err := fs.Glob(MigrationFS(), "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(migrationHistories, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		commit, frontier, recordedGaps := fields[0], fields[1], fields[2:]
		oldFiles := strings.Fields(string(historyGit(t, "ls-tree", "--name-only", commit+":internal/database/migrations")))
		var actualGaps []string
		var last string
		for _, file := range files {
			name := strings.TrimSuffix(file, ".up.sql")
			if slices.Contains(oldFiles, file) {
				last = name
			} else if name < frontier {
				actualGaps = append(actualGaps, name)
			}
		}
		if last != frontier || !slices.Equal(recordedGaps, actualGaps) {
			t.Fatalf("ledger inventory does not match source %s: frontier=%s gaps=%v", commit, last, actualGaps)
		}
		for i := range actualGaps {
			if !knownMigrationGaps(frontier, actualGaps[i:]) {
				t.Fatalf("source %s rejected after resuming %d missing migrations", commit, i)
			}
		}
	}
}
