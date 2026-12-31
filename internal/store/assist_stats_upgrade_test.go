package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistStatsPreviousReleaseHoldEnd(t *testing.T) {
	s, r := statsFixture(t)
	now := testOptions().Clock()
	end := model.HoldEnd{HeldNotice: model.HeldNotice{RunID: r.ID, Step: "build", NodeID: "build", PodUID: "pod-build", Generation: 2, HeldSince: now.Add(-70 * time.Minute)}, At: now.Add(-50 * time.Minute), Outcome: "resumed"}
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO events(repo,kind,dedupe,at,value) VALUES(?,?,?,?,json_set(?, '$.data.first_command', ?))`, r.Repo, "run.hold_ended", "previous-end", now.Format(timestampFormat), encode(model.AgentEvent{Kind: "run.hold_ended", Repo: r.Repo, RunID: r.ID, Data: json.RawMessage(encode(end))}), "oberth run logs "+r.ID+" --step build")
	requireOK(t, err)
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	// Return the current fixture to schema 28 before reopening it.
	_, err = tx.ExecContext(t.Context(), `DROP TABLE commit_pushers; DROP TABLE reviews;
DROP INDEX promotion_source_run; DROP INDEX publication_promotion_delivery; DROP INDEX publication_object_delivery; DROP INDEX run_trimmed;
DROP TRIGGER run_list_insert; DROP TRIGGER run_list_delete; DROP TRIGGER run_list_move; ALTER TABLE repositories DROP COLUMN run_count;
DROP TRIGGER run_patch_cycle_insert; DROP TRIGGER run_patch_cycle_update; DROP TRIGGER run_patch_cycle_delete; DROP TRIGGER run_patch_audit;
DROP INDEX run_list_agents; DROP INDEX run_list_facets; DROP INDEX run_patch_actors; ALTER TABLE runs DROP COLUMN patch_actors;
ALTER TABLE assist_cycles DROP COLUMN fix_sha; DROP TABLE agent_leases; DROP TRIGGER payload_list_ref_insert; DROP TABLE payload_list_refs;
DROP INDEX issue_event; DROP INDEX issue_close_audit; DROP TABLE run_issue_mentions; DROP INDEX publication_branch_delivery;
ALTER TABLE issues DROP COLUMN priority;
ALTER TABLE issues ADD COLUMN priority TEXT NOT NULL DEFAULT 'medium' CHECK(priority IN ('high','medium','low'));`)
	requireOK(t, err)
	requireOK(t, migrateObservationAccounting(t.Context(), tx))
	requireOK(t, checkLayout(t.Context(), tx, baseline28))
	requireOK(t, advanceSchema(t.Context(), tx, 28))
	requireOK(t, tx.Commit())
	requireOK(t, s.Close())
	s, err = Open(t.Context(), s.path, testOptions())
	requireOK(t, err)
	defer s.Close()
	for _, days := range []int{7, 30} {
		got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Repositories: []string{r.Repo}, Since: now.Add(-time.Duration(days) * 24 * time.Hour), Until: now})
		requireOK(t, err)
		if got.Partial || got.Totals.HoldsOffered != 5 || got.Totals.Resumes != 3 || got.Totals.MinutesNotRepeatedSamples != 1 || got.Totals.MinutesNotRepeated == nil || *got.Totals.MinutesNotRepeated != 50 {
			t.Fatalf("%dd lost historical hold evidence: %+v", days, got)
		}
	}
}

func TestAssistStatsDecodeFailureIsNotIntegrityFailure(t *testing.T) {
	for _, row := range []struct {
		name, query string
		record      storedRecord
	}{
		{"node", `UPDATE nodes SET value=json_set(value,'$.StartedAt',7)`, nodeRecord},
		{"summary", `UPDATE runs SET summary=json_set(summary,'$.created_at',7)`, runRecord},
		{"origin", `UPDATE runs SET origin=json_set(origin,'$.actor',7)`, runRecord},
		{"plan", `UPDATE runs SET admission=json_set(admission,'$.plan.entries',7)`, runRecord},
		{"steps", `UPDATE native_steps SET value='7'`, stepsRecord},
		{"missing hold data", `INSERT INTO events(repo,kind,dedupe,at,value) SELECT '', 'run.hold_ended','no-data:'||id,'',json_object('run_id',id) FROM runs`, eventRecord},
		{"hold end", `INSERT INTO events(repo,kind,dedupe,at,value) SELECT '', 'run.hold_ended','bad-end:'||id,'',json_object('run_id',id,'data',json_object('hold_generation','bad')) FROM runs`, eventRecord},
	} {
		t.Run(row.name, func(t *testing.T) { checkStatsDecodeFailure(t, row.query, row.record) })
	}
}

func checkStatsDecodeFailure(t *testing.T, query string, record storedRecord) {
	t.Helper()
	s, r := statsFixture(t)
	_, err := s.writer.ExecContext(t.Context(), query)
	requireOK(t, err)
	_, err = s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: testOptions().Clock()})
	if err == nil {
		t.Fatal("undecodable record was accepted")
	}
	p := publicerr.Classify(err)
	if p.Reason() != string(record)+" record cannot be decoded." || strings.Contains(strings.ToLower(p.Remedy()), "restore") || strings.Contains(p.Reason(), "integrity") {
		t.Fatal("decode failure claimed database damage", p)
	}
	var integrity string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `PRAGMA integrity_check`).Scan(&integrity))
	if integrity != "ok" {
		t.Fatal(integrity)
	}
}

func TestStatsIntegrityFailureKeepsRecoveryAdvice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "damaged.sqlite")
	requireOK(t, os.WriteFile(path, []byte(strings.Repeat("damaged database", 100)), 0600))
	db := pool(path, "ro", testOptions(), 1)
	defer db.Close()
	_, err := db.ExecContext(t.Context(), `SELECT name FROM sqlite_master`)
	if err == nil {
		t.Fatal("damaged database accepted")
	}
	p := publicerr.Classify(databaseError(err))
	if p.Reason() != "database integrity verification failed" || !strings.Contains(p.Remedy(), "recovery archive") {
		t.Fatal("real integrity failure lost recovery advice", p)
	}
}
