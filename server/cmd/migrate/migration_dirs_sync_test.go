// migration_dirs_sync_test.go: guards against drift between the TWO embedded
// migration directories:
//   - cmd/migrate/migrations  (the migrate binary)
//   - pkg/db/migrations       (testdb, used by all DB-backed tests)
//
// The go:embed directive cannot reference parent directories, so the files
// are physically duplicated. The providers_json drift bug (W12 P0-1) came
// from exactly this shape. This test fails with the exact differing file so
// a new migration can never land in only one copy.
package main_test

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestMigrationDirsInSync(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	a := filepath.Join(repoRoot, "cmd", "migrate", "migrations")
	b := filepath.Join(repoRoot, "pkg", "db", "migrations")

	listA := migrationFileNames(t, a)
	listB := migrationFileNames(t, b)
	if len(listA) == 0 {
		t.Fatal("cmd/migrate/migrations is empty — path resolution broke")
	}

	sort.Strings(listA)
	sort.Strings(listB)
	for i := range listA {
		if listA[i] != listB[i] {
			t.Fatalf("migration file lists differ: cmd/migrate has %v, pkg/db has %v", listA, listB)
		}
	}

	for _, name := range listA {
		aBytes, err := os.ReadFile(filepath.Join(a, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		bBytes, err := os.ReadFile(filepath.Join(b, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if string(aBytes) != string(bBytes) {
			t.Errorf("migration %s differs between cmd/migrate/migrations and pkg/db/migrations — copy the file to BOTH (this drift is how the providers_json bug happened)", name)
		}
	}
}

func migrationFileNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".sql" {
			names = append(names, e.Name())
		}
	}
	return names
}
