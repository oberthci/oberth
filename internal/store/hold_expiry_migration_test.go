package store

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldExpiryCauseMigration(t *testing.T) {
	for _, cause := range []string{"", "exec_failed", "exec_timeout", "dispatch_unknown", "generation_advanced", "patch_blocked", "source_unavailable", "native deadline", "notice window", "assist window", "4h hold cap"} {
		t.Run("cause_"+strings.ReplaceAll(cause, " ", "_"), func(t *testing.T) {
			path, fixture := migrationFixturePath(t, 24)
			s, err := Open(t.Context(), path, testOptions())
			requireOK(t, err)
			assertMigrationRecords(t, s, fixture)
			requireOK(t, s.Close())
			s, err = Open(t.Context(), path, testOptions())
			requireOK(t, err)
			r, err := s.Run(t.Context(), fixture.Run.ID)
			requireOK(t, err)
			q := stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: "build", NodeID: "node-build", PodUID: "pod-build", Kind: "cycle",
				Cycle: &stateport.AssistCycleChange{Operation: "finish", NativeUID: "workflow-fixture", Generation: 2, Outcome: "expired", Cause: cause}}
			if !q.Cycle.Valid() {
				t.Fatal("invalid test cause", cause)
			}
			// The retained fixture run is terminal; exercise its open row at the
			// production persistence boundary without reopening the run.
			requireOK(t, s.change(t.Context(), mutation{"observer", "run.assist", "run", r.ID, q.Audit("")}, func(tx *sql.Tx) error {
				return s.closeAssistCycles(t.Context(), tx, cycleWrite{run: r, q: q})
			}))
			requireOK(t, s.Close())
			s, err = Open(t.Context(), path, testOptions())
			requireOK(t, err)
			defer func() { requireOK(t, s.Close()) }()
			r, err = s.Run(t.Context(), r.ID)
			requireOK(t, err)
			if c := r.Assistance.Cycles[1]; c.Outcome != "expired" || c.Cause != cause || c.FinishedAt == nil {
				t.Fatal("expiry did not survive reopen", c)
			}
			if _, err = s.writer.ExecContext(t.Context(), `UPDATE assist_cycles SET cause='' WHERE run_id=? AND seq=2`, r.ID); err == nil {
				t.Fatal("terminal cycle became mutable")
			}
		})
	}
}

func TestHoldExpiryCauseMigrationRollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 24)
	s, err := open(t.Context(), path, testOptions(), schemaDefinition{number: 24, baseline: baseline24})
	requireOK(t, err)
	before := independentHead(t, s.readers)
	requireOK(t, s.Close())
	target := currentSchema()
	step, ok := target.migrations[24]
	if !ok {
		t.Fatal("missing schema 24 migration")
	}
	target.migrations[24] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("injected expiry migration failure")
	}}
	if s, err = open(t.Context(), path, testOptions(), target); err == nil {
		requireOK(t, s.Close())
		t.Fatal("failed migration committed")
	}
	s, err = open(t.Context(), path, testOptions(), schemaDefinition{number: 24, baseline: baseline24})
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	if !reflect.DeepEqual(before, independentHead(t, s.readers)) {
		t.Fatal("rollback changed audit head")
	}
}
