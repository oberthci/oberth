package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/stateport"
)

type schemaMigration struct {
	baseline string
	apply    func(context.Context, *sql.Tx) error
}

type schemaDefinition struct {
	number     int
	baseline   string
	migrations map[int]schemaMigration // Indexed by source version; each step advances one.
}

func currentSchema() schemaDefinition {
	return schemaDefinition{number: Schema, baseline: baseline, migrations: map[int]schemaMigration{6: {baseline: baseline6, apply: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, observationSchema)
		return err
	}}, 7: {baseline: baseline7, apply: migrateArchive}, 8: {baseline: baseline8, apply: migrateAssist}, 9: {baseline: baseline9, apply: migrateRootAssist}, 10: {baseline: baseline10, apply: migratePickupAssist}}}
}

// Archive verification uses the recorded layout without applying any step.
func (d schemaDefinition) layout(number int) (string, error) {
	if number > d.number {
		return "", refuse(newerSchema, nil)
	}
	if number == d.number {
		return d.baseline, nil
	}
	if err := d.checkMigrations(number); err != nil {
		return "", err
	}
	return d.migrations[number].baseline, nil
}

func (s *Store) prepareSchema(ctx context.Context, target schemaDefinition) error {
	number, err := readBoundProtocol(ctx, s.readers, s.options.Protocol)
	if err != nil {
		return err
	}
	if number > target.number {
		return refuse(newerSchema, nil)
	}
	// Current-schema opens retain read-only verification, even during a write.
	if number == target.number {
		return checkLayout(ctx, s.readers, target.baseline)
	}
	if err := target.checkMigrations(number); err != nil {
		return err
	}
	return migrate(ctx, s.writer, s.options.Protocol, target)
}

func (d schemaDefinition) checkMigrations(number int) error {
	for next := number; next < d.number; next++ {
		if _, ok := d.migrations[next]; !ok {
			return schemaVersionRefusal(migrationGap, number)
		}
	}
	return nil
}

// One immediate transaction covers all steps, version changes and final validation.
// All steps share the transaction that owns the version change.
func migrate(ctx context.Context, db *sql.DB, protocol stateport.Protocol, target schemaDefinition) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	number, err := readBoundProtocol(ctx, tx, protocol)
	if err != nil {
		return err
	}
	if number > target.number {
		return refuse(newerSchema, nil)
	}
	if err := target.checkMigrations(number); err != nil {
		return err
	}
	for ; number < target.number; number++ {
		if err := applyMigration(ctx, tx, number, target.migrations[number]); err != nil {
			return err
		}
	}
	if err := checkLayout(ctx, tx, target.baseline); err != nil {
		return err
	}
	if err := checkProtocol(ctx, tx, stateport.Options{Protocol: protocol, Schema: target.number}); err != nil {
		return err
	}
	if _, err := verifyAudit(ctx, tx, protocol.AuditDomain); err != nil {
		return err
	}
	return databaseError(tx.Commit())
}

func applyMigration(ctx context.Context, tx *sql.Tx, number int, step schemaMigration) error {
	if err := checkLayout(ctx, tx, step.baseline); err != nil {
		return err
	}
	if err := step.apply(ctx, tx); err != nil {
		return databaseError(err)
	}
	// The ordinary write fence is removed and restored within the same transaction.
	var trigger string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE name='protocol_immutable'`).Scan(&trigger); err != nil {
		return databaseError(err)
	}
	if _, err := tx.ExecContext(ctx, `DROP TRIGGER protocol_immutable`); err != nil {
		return databaseError(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE protocol SET schema_number=? WHERE singleton=1`, number+1); err != nil {
		return databaseError(err)
	}
	_, err := tx.ExecContext(ctx, trigger)
	return databaseError(err)
}

func migrateArchive(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, archiveMigration)
	return err
}

func migrateAssist(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, assistMigration)
	return err
}

func migrateRootAssist(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
DROP INDEX assist_open_node;
DROP TRIGGER assist_cycle_terminal;
ALTER TABLE assist_cycles RENAME TO assist_cycles_v9;
`+rootAssistMigration+`
INSERT INTO assist_cycles SELECT * FROM assist_cycles_v9;
DROP TABLE assist_cycles_v9;
`)
	return err
}

func migratePickupAssist(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
DROP INDEX assist_open_node;
DROP TRIGGER assist_cycle_terminal;
ALTER TABLE assist_cycles RENAME TO assist_cycles_v10;
`+pickupAssistMigration+`
INSERT INTO assist_cycles SELECT run_id,seq,step,
 CASE WHEN EXISTS(SELECT 1 FROM audit a WHERE a.resource_type='run' AND a.resource_id=assist_cycles_v10.run_id
 AND a.action='run.assist' AND json_extract(a.details,'$.NodeID')=assist_cycles_v10.node_id
 AND json_extract(a.details,'$.PodUID')=assist_cycles_v10.pod_uid
 AND json_extract(a.details,'$.Cycle.NativeUID')=assist_cycles_v10.native_uid
 AND json_extract(a.details,'$.Cycle.Generation')=assist_cycles_v10.hold_generation
 AND json_extract(a.details,'$.Cycle.Operation')='pickup') THEN coalesce((SELECT a.actor FROM audit a
 WHERE a.resource_type='run' AND a.resource_id=assist_cycles_v10.run_id AND a.action='run.assist'
 AND json_extract(a.details,'$.NodeID')=assist_cycles_v10.node_id
 AND json_extract(a.details,'$.PodUID')=assist_cycles_v10.pod_uid
 AND json_extract(a.details,'$.Cycle.NativeUID')=assist_cycles_v10.native_uid
 AND json_extract(a.details,'$.Cycle.Generation')=assist_cycles_v10.hold_generation
 AND json_extract(a.details,'$.Cycle.Operation') IN ('exec','resume') ORDER BY a.id LIMIT 1),'') ELSE actor END,
 native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome,exit_code,cause,before_digest,after_digest,patch_digest,patch_size,patch_files,patch_state
 FROM assist_cycles_v10;
DROP TABLE assist_cycles_v10;
`)
	return err
}
