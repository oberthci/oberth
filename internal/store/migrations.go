package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/oberthci/oberth/internal/publicerr"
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
	return schemaDefinition{number: Schema, baseline: baseline, migrations: map[int]schemaMigration{
		22: {baseline: baseline22, apply: migrateIssueState},
		23: {baseline: baseline23, apply: migrateIssuePriority},
		24: {baseline: baseline24, apply: migrateHoldExpiryCauses},
		25: {baseline: baseline25, apply: migrateObservationAccounting},
		26: {baseline: baseline26, apply: migrateCertificateRecords},
		27: {baseline: baseline27, apply: migrateMilestoneMembership},
		28: {baseline: baseline28, apply: migrateEventAdvice},
		29: {baseline: baseline29, apply: func(ctx context.Context, tx *sql.Tx) error {
			if err := migratePayloadListRefs(ctx, tx); err != nil {
				return err
			}
			return migrateObservationAccountingRemoval(ctx, tx)
		}},
		30: {baseline: baseline30, apply: migrateAgentLeases},
		31: {baseline: baseline31, apply: migrateScopedAgentLeases},
		32: {baseline: baseline32, apply: func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, assistFixSchema)
			return databaseError(err)
		}},
		33: {baseline: baseline33, apply: migrateIssueViews},
		35: {baseline: baseline35, apply: func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, reviewSchema+backfillPushers)
			return databaseError(err)
		}},
		34: {baseline: baseline34, apply: func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, proofLogSchema)
			return databaseError(err)
		}},
	}}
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
		var old *stateport.OldSchemaError
		if errors.As(err, &old) {
			return publicerr.New(publicerr.SchemaRefused, fmt.Sprintf("Database schema %d is too old.", old.Schema), publicerr.Classify(err).Remedy(), old)
		}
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

// The source, numbered steps and final validation share one transaction.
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
	if _, err := verifyAudit(ctx, tx, protocol.AuditDomain); err != nil {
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
	return advanceSchema(ctx, tx, number+1)
}

func advanceSchema(ctx context.Context, tx *sql.Tx, number int) error {
	// The ordinary write fence is removed and restored within the same transaction.
	var trigger string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE name='protocol_immutable'`).Scan(&trigger); err != nil {
		return databaseError(err)
	}
	if _, err := tx.ExecContext(ctx, `DROP TRIGGER protocol_immutable`); err != nil {
		return databaseError(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE protocol SET schema_number=? WHERE singleton=1`, number); err != nil {
		return databaseError(err)
	}
	_, err := tx.ExecContext(ctx, trigger)
	return databaseError(err)
}
