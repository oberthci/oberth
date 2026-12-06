package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func frozenSchema12() schemaDefinition {
	current := currentSchema()
	delete(current.migrations, 12)
	return schemaDefinition{number: 12, baseline: baseline12, migrations: current.migrations}
}

func historicalExclusionFixture(t *testing.T) map[string]stateport.Run {
	t.Helper()
	body, err := os.ReadFile("testdata/migrations/schema12.json")
	requireOK(t, err)
	var oracle struct{ Historical map[string]stateport.Run }
	requireOK(t, json.Unmarshal(body, &oracle))
	if len(oracle.Historical) != 9 {
		t.Fatal("fixture lacks historical evidence cross-product")
	}
	return oracle.Historical
}

func historicalExclusion(id string) model.AssistanceExclusion {
	switch id {
	case "historical-cycle", "historical-held":
		return model.AssistanceExclusion{Reason: "held", Step: "build"}
	case "historical-expired":
		return model.AssistanceExclusion{Reason: "hold expired", Step: "build"}
	case "historical-replaced":
		return model.AssistanceExclusion{Reason: "pod replaced", Step: "build"}
	case "historical-root":
		return model.AssistanceExclusion{Reason: "held", Step: ""}
	case "historical-resumed":
		return model.AssistanceExclusion{Reason: "resumed", Step: "build"}
	case "historical-resume-missing":
		return model.AssistanceExclusion{Reason: "resumed", Step: "(unknown)"}
	case "historical-unused":
		return model.AssistanceExclusion{}
	default:
		return model.AssistanceExclusion{Reason: "hold state unknown", Step: "(unknown)"}
	}
}

func TestSchema13BackfillsDurableAssistanceHistory(t *testing.T) {
	path, fixture := migrationFixturePath(t, 12)
	before := historicalExclusionFixture(t)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	assertMigrationRecords(t, s, fixture)
	if !reflect.DeepEqual(migrationCycleRows(t, s), fixture.CycleRows) {
		t.Fatal("backfill changed retained cycle receipts")
	}
	for name, old := range before {
		got, err := s.Run(t.Context(), old.ID)
		requireOK(t, err)
		want := old.Clone()
		want.Origin.AssistanceExclusion = historicalExclusion(name)
		if encode(got) != encode(want) {
			t.Fatal("upgrade lost recovered cause/step or changed retained run", old.ID, encode(got), encode(want))
		}
	}
	// An existing assisted flag must not suppress a later intervention's explanation.
	r, err := s.Run(t.Context(), before["historical-cycle"].ID)
	requireOK(t, err)
	r = cycleWriteForTest(t, s, "operator", cycleIntent(r, "build", 1))
	requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	execute(t, s.writer, `DELETE FROM events WHERE kind='run.held'`)
	execute(t, s.writer, `DELETE FROM nodes`)
	execute(t, s.writer, `DELETE FROM assist_cycles`)
	requireOK(t, s.Close())
	s, err = Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer s.Close()
	for name, old := range before {
		got, err := s.Run(t.Context(), old.ID)
		requireOK(t, err)
		if got.Origin.AssistanceExclusion != historicalExclusion(name) {
			t.Fatal("reopen recomputed frozen historical explanation", old.ID, got.Origin)
		}
	}
}

func TestSchema13BackfillRollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 12)
	target := currentSchema()
	step := target.migrations[12]
	target.migrations[12] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("migration interrupted")
	}}
	if _, err := open(t.Context(), path, testOptions(), target); err == nil {
		t.Fatal("interrupted history backfill committed")
	}
	s, err := open(t.Context(), path, testOptions(), frozenSchema12())
	requireOK(t, err)
	defer s.Close()
	assertMigrationRecords(t, s, fixture)
	for _, old := range historicalExclusionFixture(t) {
		got, err := migrationRunForTest(t.Context(), s, old.ID)
		requireOK(t, err)
		if encode(got) != encode(old) {
			t.Fatal("failed backfill leaked a cause or changed history", old.ID)
		}
	}
	requireOK(t, checkLayout(t.Context(), s.readers, baseline12))
}

func TestSchema13BackfillPagesAndPreservesKnownFacts(t *testing.T) {
	path, fixture := migrationFixturePath(t, 12)
	s, err := open(t.Context(), path, testOptions(), frozenSchema12())
	requireOK(t, err)
	for i := range 130 {
		r := seedSchema12Run(t, s, fmt.Sprintf("page-%03d", i))
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET origin=json_set(origin,'$.assisted',json('true')) WHERE id=?`, r.ID)
		requireOK(t, err)
	}
	want := `{"reason":"held","step":""}`
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET origin=json_set(origin,'$.assistance_exclusion',json(?),'$.extra_history','retained') WHERE id=?`, want, fixture.Run.ID)
	requireOK(t, err)
	var before string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT origin FROM runs WHERE id=?`, fixture.Run.ID).Scan(&before))
	requireOK(t, s.Close())
	s, err = Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer s.Close()
	var after string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT origin FROM runs WHERE id=?`, fixture.Run.ID).Scan(&after))
	if after != before {
		t.Fatal("backfill rewrote a known cause or unknown JSON")
	}
	for i := range 130 {
		r, err := s.Run(t.Context(), fmt.Sprintf("page-%03d", i))
		requireOK(t, err)
		if r.Origin.AssistanceExclusion != (model.AssistanceExclusion{Reason: "hold state unknown", Step: "(unknown)"}) || r.Revision != 1 {
			t.Fatal("backfill stopped at a page or changed revision", r.ID, r.Origin, r.Revision)
		}
	}
}

// Seed historical inline rows directly: the current writer only writes the
// current schema. These tests exercise the schema-12 backfill, not acceptance.
func seedSchema12Run(t *testing.T, s *Store, id string) stateport.Run {
	t.Helper()
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending)
 SELECT ?,repo_id,ref,'queued',0,'{"actor":"operator","trigger":"branch"}',
 json_set(summary,'$.id',?,'$.status','queued','$.finished_at',null),admission,step_count,steps_planned_exact,steps_pending FROM runs WHERE id='migration-run'`, id, id)
	requireOK(t, err)
	r, err := migrationRunForTest(t.Context(), s, id)
	requireOK(t, err)
	return r
}
