package store

import (
	"context"
	"database/sql"
	"errors"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
)

func frozenSchema10() schemaDefinition {
	current := currentSchema()
	delete(current.migrations, 10)
	delete(current.migrations, 11)
	return schemaDefinition{number: 10, baseline: baseline10, migrations: current.migrations}
}

func TestSchema10To11PickupActor(t *testing.T) {
	path, fixture := migrationFixturePath(t, 10)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	version, _, err := s.StateMetadata(t.Context())
	requireOK(t, err)
	if version != Schema {
		t.Fatal("pickup migration did not advance", version)
	}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,outcome) VALUES(?,3,'','','native','root','pod',1,'2026-11-16T12:00:00Z','open')`, fixture.Run.ID)
	requireOK(t, err)
	if _, err = s.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,outcome) VALUES(?,4,'','','native','root','pod',2,'2026-11-16T12:00:00Z','open')`, fixture.Run.ID); err == nil {
		t.Fatal("pickup migration lost open-node index")
	}
	if _, err = s.writer.ExecContext(t.Context(), `UPDATE assist_cycles SET actor='' WHERE seq=1`); err == nil {
		t.Fatal("pickup migration lost closed-cycle guard")
	}
}

func TestSchema11PickupMigrationRollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 10)
	target := currentSchema()
	step := target.migrations[10]
	target.migrations[10] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("pickup migration refused")
	}}
	if _, err := open(t.Context(), path, testOptions(), target); err == nil {
		t.Fatal("failed pickup migration committed")
	}
	s, err := open(t.Context(), path, testOptions(), frozenSchema10())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	requireOK(t, checkLayout(t.Context(), s.readers, baseline10))
	assertMigrationRecords(t, s, fixture)
}

func TestSchema11RepairsPickupOperators(t *testing.T) {
	path, fixture := migrationFixturePath(t, 10)
	old, err := open(t.Context(), path, testOptions(), frozenSchema10())
	requireOK(t, err)
	for i, op := range []string{"", "exec", "resume"} {
		node := []string{"pickup-only", "pickup-exec", "pickup-resume"}[i]
		_, err = old.writer.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,outcome) VALUES(?,?,'build','reader','native',?,'pod',1,'2026-11-16T12:00:00Z','open')`, fixture.Run.ID, i+3, node)
		requireOK(t, err)
		q := stateport.HoldAction{RunID: fixture.Run.ID, NodeID: node, PodUID: "pod", Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "pickup", NativeUID: "native", Generation: 1}}
		requireOK(t, old.change(t.Context(), mutation{"reader", "run.assist", "run", fixture.Run.ID, q.Audit("")}, func(*sql.Tx) error { return nil }))
		if op != "" {
			q.Cycle.Operation = op
			requireOK(t, old.change(t.Context(), mutation{"fixer", "run.assist", "run", fixture.Run.ID, q.Audit("")}, func(*sql.Tx) error { return nil }))
			requireOK(t, old.change(t.Context(), mutation{"later", "run.assist", "run", fixture.Run.ID, q.Audit("")}, func(*sql.Tx) error { return nil }))
		}
	}
	_, err = old.writer.ExecContext(t.Context(), `UPDATE assist_cycles SET outcome='failed',finished_at='2026-11-16T12:00:01Z' WHERE run_id=? AND seq=5`, fixture.Run.ID)
	requireOK(t, err)
	head := independentHead(t, old.readers)
	requireOK(t, old.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	if head != independentHead(t, s.readers) {
		t.Fatal("operator migration rewrote audit")
	}
	for i, want := range []string{"", "fixer", "fixer"} {
		var actor string
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT actor FROM assist_cycles WHERE run_id=? AND seq=?`, fixture.Run.ID, i+3).Scan(&actor))
		if actor != want {
			t.Fatal("migration retained the reader as operator", actor, want)
		}
	}
}
