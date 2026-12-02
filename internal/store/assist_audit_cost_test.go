package store

import (
	"fmt"
	"testing"
	"time"
)

// The measured step excludes fixture creation and the independent audit-chain verification.
func TestPickupAssistMigrationCost(t *testing.T) {
	for _, unrelated := range []int{0, 100000} {
		t.Run(fmt.Sprint(unrelated), func(t *testing.T) {
			path, fixture := migrationFixturePath(t, 10)
			s, err := open(t.Context(), path, testOptions(), frozenSchema10())
			requireOK(t, err)
			defer func() { requireOK(t, s.Close()) }()
			tx, err := s.writer.BeginTx(t.Context(), nil)
			requireOK(t, err)
			defer func() { _ = tx.Rollback() }()
			_, err = tx.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 3 UNION ALL SELECT i+1 FROM n WHERE i<252)
INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,outcome)
SELECT ?,i,'build','reader','native','node-'||i,'pod',1,'2026-11-16T12:00:00Z','open' FROM n`, fixture.Run.ID)
			requireOK(t, err)
			if unrelated > 0 {
				_, err = tx.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash) SELECT 'operator','unrelated','run','other','{}','now','','' FROM n`, unrelated)
				requireOK(t, err)
			}
			_, err = tx.ExecContext(t.Context(), `INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash)
SELECT 'reader','run.assist','run',run_id,json_object('NodeID',node_id,'PodUID',pod_uid,'Cycle',json_object('NativeUID',native_uid,'Generation',hold_generation,'Operation','pickup')),'now','','' FROM assist_cycles;
INSERT INTO audit(actor,action,resource_type,resource_id,details,created_at,previous,hash)
SELECT 'fixer','run.assist','run',run_id,json_object('NodeID',node_id,'PodUID',pod_uid,'Cycle',json_object('NativeUID',native_uid,'Generation',hold_generation,'Operation','exec')),'now','','' FROM assist_cycles`)
			requireOK(t, err)
			started := time.Now() //nolint:forbidigo // Measure the real migration step, outside fixture creation.
			requireOK(t, migratePickupAssist(t.Context(), tx))
			t.Logf("252 cycles, %d unrelated audits: %s", unrelated, time.Since(started)) //nolint:forbidigo // Record measured migration cost.
			var wrong int
			requireOK(t, tx.QueryRowContext(t.Context(), `SELECT count(*) FROM assist_cycles WHERE actor!='fixer'`).Scan(&wrong))
			if wrong != 0 {
				t.Fatal("migration lost first operator", wrong)
			}
		})
	}
}
