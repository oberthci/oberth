package store

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestEssentialBackupIgnoresSQLiteStatistics(t *testing.T) {
	s := essentialFixture(t)
	execute(t, s.writer, `ANALYZE`)
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_stat1`).Scan(&count))
	if count == 0 {
		t.Fatal("ANALYZE did not populate statistics")
	}
	var statistics string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT group_concat(name, ' ') FROM sqlite_master WHERE name GLOB 'sqlite_stat*'`).Scan(&statistics))
	t.Logf("ANALYZE created %s", statistics)
	for _, history := range []bool{false, true} {
		t.Run(map[bool]string{false: "essential", true: "history"}[history], func(t *testing.T) {
			restored, _ := scopeRoundTrip(t, s, history)
			assertEssentialTables(t, s, restored)
			if history {
				for _, name := range strings.Fields(statistics) {
					if !reflect.DeepEqual(backupRows(t, s.readers, name), backupRows(t, restored.readers, name)) {
						t.Errorf("history backup changed %s", name)
					}
				}
				return
			}
			assertEmptyHistory(t, restored)
			var copied int
			requireOK(t, restored.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_master WHERE name GLOB 'sqlite_stat*'`).Scan(&copied))
			if copied != 0 {
				t.Fatal("essential backup copied SQLite statistics")
			}
		})
	}
}

func TestEssentialBackupNamesUnknownTable(t *testing.T) {
	for _, name := range []string{"unexpected", "sqliteXstat1"} {
		t.Run(name, func(t *testing.T) {
			s := testStore(t)
			execute(t, s.writer, `CREATE TABLE "`+name+`"(value TEXT)`)
			options := backupOptions(s)
			options.WithHistory = false
			var archive bytes.Buffer
			_, err := s.Snapshot(t.Context(), options, &archive)
			requireCode(t, err, publicerr.SchemaRefused)
			problem := publicerr.Classify(err)
			if problem.Reason() != "Unknown table; review database layout" {
				t.Fatal("unknown table lacks scope remedy", problem)
			}
			if problem.Remedy() != "Preserve this database and report the table name; Oberth does not create it." {
				t.Fatal("unknown table lacks preservation advice", problem)
			}
			requireOK(t, publicerr.CheckMessage(problem.Reason(), 40))
			if !strings.Contains(problem.Detail, name) || archive.Len() != 0 {
				t.Fatal("unknown table lacks detail or emitted archive", problem, archive.Len())
			}
		})
	}
}
