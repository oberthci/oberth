package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/store/storetest"
)

func testOptions() Options {
	// Evidence assertions must not depend on how busy the test node is.
	return Options{Protocol: stateport.DefaultProtocol(), IssueDeliveryBudget: time.Minute, Clock: func() time.Time { return time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC) }}
}

//nolint:gochecknoglobals // Each test opens a private copy of one closed database image.
var baselineDatabase = storetest.New(func(t *testing.T, path string) {
	s, err := Create(t.Context(), path, testOptions())
	requireOK(t, err)
	requireOK(t, s.Close())
})

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.Context(), baselineDatabase.Path(t), testOptions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func backupOptions(s *Store) stateport.Options {
	return stateport.Options{Protocol: s.options.Protocol, Schema: Schema, WithHistory: true}
}

func TestBackupPortContract(t *testing.T) {
	t.Parallel()
	contracttest.RunContract(t, func(t *testing.T, index int) contracttest.Fixture {
		t.Helper()
		options := testOptions()
		if index == 1 {
			options.Protocol.SchemaIdentity += "-other"
		}
		if index == 3 {
			options.Protocol.AuditDomain += "-other"
		}
		var s *Store
		if index == 0 || index == 2 {
			s = testStore(t)
		} else {
			var err error
			s, err = Create(t.Context(), filepath.Join(t.TempDir(), "state.sqlite"), options)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			})
		}
		// Explicit setup is the independent content oracle, not an authority-path test.
		if _, err := s.writer.ExecContext(t.Context(), `INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://oberth.ci','source')`); err != nil {
			t.Fatal(err)
		}
		expected := backupOptions(s)
		foreignSchemaFixture(t, s, index, &expected)
		head := stateport.AuditHead{SHA256: genesis()}
		return contracttest.Fixture{Port: backupForTest(t, s), Options: expected, WantContent: "origin/team", WantHead: head, Read: readDestination}
	})
}

func readDestination(t *testing.T, path string) (string, stateport.AuditHead, bool) {
	t.Helper()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return "", stateport.AuditHead{}, false
	}
	db := pool(path, "ro", testOptions(), 1)
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	var name, org string
	var head stateport.AuditHead
	if err := db.QueryRowContext(t.Context(), `SELECT name,org FROM upstreams`).Scan(&name, &org); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT id,hash FROM audit_head`).Scan(&head.ID, &head.SHA256); err != nil {
		t.Fatal(err)
	}
	return name + "/" + org, head, true
}

func execute(t *testing.T, db *sql.DB, statement string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), statement); err != nil {
		t.Fatal(err)
	}
}

func foreignSchemaFixture(t *testing.T, s *Store, index int, expected *stateport.Options) {
	t.Helper()
	if index == 2 {
		execute(t, s.writer, `DROP INDEX run_hold_candidates`)
		execute(t, s.writer, `DROP TABLE receive_heads`)
		execute(t, s.writer, `DROP TABLE issue_sessions`)
		execute(t, s.writer, `DROP TABLE issue_leases`)
		execute(t, s.writer, `DROP TABLE payloads`)
		execute(t, s.writer, `DROP INDEX assist_stats_window`)
		execute(t, s.writer, `DROP INDEX assist_refusal_time`)
		execute(t, s.writer, `DROP TABLE assist_cycles`)
		execute(t, s.writer, `DROP INDEX assist_audit_cycle`)
		execute(t, s.writer, `DROP INDEX assist_audit_failure`)
		// Foreign archives use a supported frozen layout, so Snapshot can emit
		// them while the destination still refuses their different binding.
		execute(t, s.writer, `DROP TABLE native_timing`)
		execute(t, s.writer, `DROP TABLE observations`)
		for _, statement := range []string{
			`ALTER TABLE repositories DROP COLUMN ssh_key_fingerprint`,
			`ALTER TABLE runs DROP COLUMN archive_trimmed`,
			`ALTER TABLE runs DROP COLUMN archive_generation`,
			`ALTER TABLE runs DROP COLUMN archive_handoff`,
			`ALTER TABLE runs DROP COLUMN archive_unknown`,
			`ALTER TABLE purge DROP COLUMN version`,
			`ALTER TABLE purge DROP COLUMN snapshot`,
			`ALTER TABLE purge DROP COLUMN begun_at`,
			`ALTER TABLE purge DROP COLUMN completed_at`,
		} {
			execute(t, s.writer, statement)
		}
		var trigger string
		if err := s.writer.QueryRowContext(t.Context(), `SELECT sql FROM sqlite_master WHERE name='protocol_immutable'`).Scan(&trigger); err != nil {
			t.Fatal(err)
		}
		for _, statement := range []string{`DROP TRIGGER protocol_immutable`, `UPDATE protocol SET schema_number=6`, trigger} {
			if _, err := s.writer.ExecContext(t.Context(), statement); err != nil {
				t.Fatal(err)
			}
		}
		expected.Schema = 6
		requireOK(t, checkLayout(t.Context(), s.readers, baseline6))
	}
}

func TestNativeSchemaVersionIsPersisted(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	var version int
	if err := s.readers.QueryRowContext(t.Context(), `SELECT schema_number FROM protocol`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != Schema || backupOptions(s).Schema != Schema {
		t.Fatal("native progress schema is not versioned", Schema, version)
	}
}
