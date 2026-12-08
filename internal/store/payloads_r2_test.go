package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPayloadMigrationCrosses18BeforeLaterTarget(t *testing.T) {
	for _, resumed := range []bool{false, true} {
		t.Run(fmt.Sprint(resumed), func(t *testing.T) {
			path, fixture := migrationFixturePath(t, 17)
			if resumed {
				db := pool(path, "rw", testOptions(), 1)
				_, err := db.ExecContext(t.Context(), payloadSchema)
				requireOK(t, err)
				_, err = payloadBatch(t.Context(), db, payloadColumn{"runs", "admission", "admission"}, 0)
				requireOK(t, err)
				requireOK(t, db.Close())
			}
			target := currentSchema()
			target.number = 19
			target.baseline = baseline18 + `CREATE TABLE after_payloads(value TEXT);`
			target.migrations[18] = schemaMigration{baseline: baseline18, apply: func(ctx context.Context, tx *sql.Tx) error {
				// The next migration must see fully converted rows, not just the new table.
				var body []byte
				if err := tx.QueryRowContext(ctx, `SELECT admission FROM runs WHERE id=?`, fixture.Run.ID).Scan(&body); err != nil {
					return err
				}
				if _, err := resolvePayloadJSON(ctx, tx, body, "admission"); err != nil {
					return err
				}
				_, err := tx.ExecContext(ctx, `CREATE TABLE after_payloads(value TEXT); INSERT INTO after_payloads VALUES('after conversion');`)
				return err
			}}
			for range 2 {
				s, err := open(t.Context(), path, testOptions(), target)
				requireOK(t, err)
				assertMigrationRecords(t, s, fixture)
				requireOK(t, checkProtocol(t.Context(), s.readers, stateport.Options{Protocol: testOptions().Protocol, Schema: 19}))
				var marker string
				requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM after_payloads`).Scan(&marker))
				if marker != "after conversion" {
					t.Fatal("later migration did not run")
				}
				requireOK(t, s.Close())
			}
		})
	}
}

func TestPayloadReadersRefuseInline(t *testing.T) {
	for _, tc := range []struct{ kind, body, path string }{
		{"admission", `{"workflow":{}}`, "admission.workflow"},
		{"admission", `{"source_bindings":[{"export":{}}]}`, "admission.source_bindings.[].export"},
		{"audit", `{"sources":[{"export":{}}]}`, "audit.sources.[].export"},
		{"receive", `{"Runs":[{"Actions":[{"details":"{\"sources\":[{\"export\":{}}]}"}]}]}`, "audit.sources.[].export"},
	} {
		t.Run(tc.kind+tc.path, func(t *testing.T) {
			s := testStore(t)
			tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
			requireOK(t, err)
			defer func() { _ = tx.Rollback() }()
			_, err = resolvePayloadJSON(t.Context(), tx, []byte(tc.body), tc.kind)
			requireCode(t, err, publicerr.SchemaRefused)
			var problem *publicerr.Error
			if !errors.As(err, &problem) || !strings.Contains(problem.Detail, "Inline payload at "+tc.path) {
				t.Fatal("inline refusal lost its path", err)
			}
		})
	}
}

func TestPayloadAuditBatchChecksPersistedBytesBeforeCommit(t *testing.T) {
	path, _ := migrationFixturePath(t, 17)
	db := pool(path, "rw", testOptions(), 1)
	defer db.Close()
	_, err := db.ExecContext(t.Context(), payloadSchema)
	requireOK(t, err)
	tx, err := db.BeginTx(t.Context(), nil)
	requireOK(t, err)
	records, err := readPayloadBatch(t.Context(), tx, payloadColumn{"audit", "details", "audit"}, 0)
	requireOK(t, err)
	requireOK(t, tx.Rollback())
	if len(records) < 2 {
		t.Fatal("fixture must exercise rollback of multiple rows")
	}
	// Run rewrites committed by an earlier batch must survive a failed audit batch.
	_, err = payloadBatch(t.Context(), db, payloadColumn{"runs", "admission", "admission"}, 0)
	requireOK(t, err)
	var copies int
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM payloads`).Scan(&copies))
	var changedID int64
	for _, r := range records {
		if bytes.Contains(r.body, []byte(`"sources"`)) {
			changedID = r.id
		}
	}
	if changedID == 0 {
		t.Fatal("fixture must include a binding audit row")
	}
	// A late row is changed after the UPDATE. Valid JSON and valid references
	// still resolve, but the lexical difference must prevent this batch's commit.
	_, err = db.ExecContext(t.Context(), fmt.Sprintf(`CREATE TRIGGER damage_audit AFTER UPDATE ON audit WHEN new.id=%d BEGIN UPDATE audit SET details=' ' || new.details WHERE id=new.id; END;`, changedID))
	requireOK(t, err)
	_, err = payloadBatch(t.Context(), db, payloadColumn{"audit", "details", "audit"}, 0)
	requireCode(t, err, publicerr.SchemaRefused)
	if !strings.Contains(fmt.Sprint(err), "Audit payload rewrite changed") {
		t.Fatal("batch failed without checking original bytes", err)
	}
	for _, r := range records {
		var body []byte
		requireOK(t, db.QueryRowContext(t.Context(), `SELECT details FROM audit WHERE rowid=?`, r.id).Scan(&body))
		if !bytes.Equal(body, r.body) {
			t.Fatal("failed batch committed rewritten audit", r.id)
		}
	}
	var after int
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM payloads`).Scan(&after))
	if after != copies {
		t.Fatal("failed batch retained payload writes", copies, after)
	}
	if _, err = db.ExecContext(t.Context(), `UPDATE audit SET details=details`); err == nil {
		t.Fatal("failed batch removed audit write fence")
	}
	_, err = db.ExecContext(t.Context(), `DROP TRIGGER damage_audit`)
	requireOK(t, err)
	// The untouched originals and earlier committed references remain verifiable.
	tx, err = db.BeginTx(t.Context(), nil)
	requireOK(t, err)
	_, err = verifyMigrationAudit(t.Context(), tx, testOptions().Protocol.AuditDomain)
	requireOK(t, err)
	var body []byte
	requireOK(t, tx.QueryRowContext(t.Context(), `SELECT admission FROM runs LIMIT 1`).Scan(&body))
	_, err = resolvePayloadJSON(t.Context(), tx, body, "admission")
	requireOK(t, err)
	requireOK(t, tx.Rollback())
	_, err = payloadBatch(t.Context(), db, payloadColumn{"audit", "details", "audit"}, 0)
	requireOK(t, err)
}
