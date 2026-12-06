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
	}}, 7: {baseline: baseline7, apply: migrateArchive}, 8: {baseline: baseline8, apply: migrateAssist}, 9: {baseline: baseline9, apply: migrateRootAssist}, 10: {baseline: baseline10, apply: migratePickupAssist}, 11: {baseline: baseline11, apply: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, retentionAuditMigration)
		return err
	}}, 12: {baseline: baseline12, apply: migrateAssistanceExclusions}, 13: {baseline: baseline13, apply: addNativeTiming}, 14: {baseline: baseline14, apply: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, repositorySSHKeyMigration)
		return err
	}}, 15: {baseline: baseline15, apply: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, assistFailureIndex)
		return err
	}}, 16: {baseline: baseline16, apply: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, assistStatsIndexes)
		return err
	}}, 17: {baseline: baseline17, apply: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, payloadSchema)
		return err
	}}}}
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

// Small schema steps remain atomic; schema 18 converts large payloads in batches.
func migrate(ctx context.Context, db *sql.DB, protocol stateport.Protocol, target schemaDefinition) error {
	if target.number >= 18 {
		number, err := readBoundProtocol(ctx, db, protocol)
		if err != nil {
			return err
		}
		if number >= 18 {
			return migrateAtomic(ctx, db, protocol, target)
		}
		if number < 17 {
			previous := target
			previous.number, previous.baseline = 17, baseline17
			if err := migrate(ctx, db, protocol, previous); err != nil {
				return err
			}
		}
		payloadTarget := target
		payloadTarget.number = 18
		if target.number > 18 {
			payloadTarget.baseline = target.migrations[18].baseline
		}
		if err := migratePayloads(ctx, db, protocol, payloadTarget); err != nil {
			return err
		}
		return migrateAtomic(ctx, db, protocol, target)
	}

	return migrateAtomic(ctx, db, protocol, target)
}

// One immediate transaction covers the small steps and their final validation.
func migrateAtomic(ctx context.Context, db *sql.DB, protocol stateport.Protocol, target schemaDefinition) error {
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
	verify := verifyAudit
	if target.number < 18 {
		verify = verifyMigrationAudit
	}
	if _, err := verify(ctx, tx, protocol.AuditDomain); err != nil {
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
	_, err := tx.ExecContext(ctx, assistAuditIndex+`
DROP INDEX assist_open_node;
DROP TRIGGER assist_cycle_terminal;
ALTER TABLE assist_cycles RENAME TO assist_cycles_v10;
`+pickupAssistMigration+pickupAssistCopy+`
DROP TABLE assist_cycles_v10;
DROP INDEX assist_audit_cycle;
`)
	return err
}

// Materialize the assist history once, then join each cycle to its first operator.
const pickupAssistCopy = `
WITH operators AS MATERIALIZED (
 SELECT resource_id AS run_id,json_extract(details,'$.NodeID') AS node_id,
 json_extract(details,'$.PodUID') AS pod_uid,json_extract(details,'$.Cycle.Generation') AS generation,
 json_extract(details,'$.Cycle.NativeUID') AS native_uid,
 max(json_extract(details,'$.Cycle.Operation')='pickup') AS pickup,
 min(CASE WHEN json_extract(details,'$.Cycle.Operation') IN ('exec','resume') THEN id END) AS first_operator
 FROM audit WHERE resource_type='run' AND action='run.assist'
 GROUP BY resource_id,json_extract(details,'$.NodeID'),json_extract(details,'$.PodUID'),
 json_extract(details,'$.Cycle.Generation'),json_extract(details,'$.Cycle.NativeUID')
)
INSERT INTO assist_cycles SELECT c.run_id,c.seq,c.step,
 CASE WHEN o.pickup THEN coalesce(a.actor,'') ELSE c.actor END,
 c.native_uid,c.node_id,c.pod_uid,c.hold_generation,c.started_at,c.finished_at,c.outcome,c.exit_code,
 c.cause,c.before_digest,c.after_digest,c.patch_digest,c.patch_size,c.patch_files,c.patch_state
 FROM assist_cycles_v10 c LEFT JOIN operators o ON o.run_id=c.run_id AND o.node_id=c.node_id
 AND o.pod_uid=c.pod_uid AND o.generation=c.hold_generation AND o.native_uid=c.native_uid
 LEFT JOIN audit a ON a.id=o.first_operator;
`
