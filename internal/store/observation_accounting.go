package store

import (
	"context"
	"database/sql"
)

// Schemas 26 to 29 kept per-owner Task counts for the owned events_wait standing
// watch. The 25-to-26 step stays for older databases; 29-to-30 removes them.
const observationAccountingSchema = `
CREATE TABLE observation_owners(
 owner TEXT PRIMARY KEY,
 retained INTEGER NOT NULL CHECK(retained>=0)
) WITHOUT ROWID;
CREATE INDEX observation_owner_expiry ON observations(owner,expires);
CREATE INDEX observation_working_expiry ON observations(owner,expires) WHERE status='working';
CREATE TRIGGER observation_insert AFTER INSERT ON observations BEGIN
 INSERT INTO observation_owners VALUES(NEW.owner,1)
 ON CONFLICT(owner) DO UPDATE SET retained=retained+1;
END;
CREATE TRIGGER observation_delete AFTER DELETE ON observations BEGIN
 UPDATE observation_owners SET retained=retained-1 WHERE owner=OLD.owner;
 DELETE FROM observation_owners WHERE owner=OLD.owner AND retained=0;
END;
CREATE TRIGGER observation_owner_update AFTER UPDATE OF owner ON observations WHEN OLD.owner<>NEW.owner BEGIN
 UPDATE observation_owners SET retained=retained-1 WHERE owner=OLD.owner;
 DELETE FROM observation_owners WHERE owner=OLD.owner AND retained=0;
 INSERT INTO observation_owners VALUES(NEW.owner,1)
 ON CONFLICT(owner) DO UPDATE SET retained=retained+1;
END;
`

func migrateObservationAccounting(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, observationAccountingSchema); err != nil {
		return databaseError(err)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO observation_owners SELECT owner,count(*) FROM observations GROUP BY owner`)
	return databaseError(err)
}

// The schema 30 layout drops the counts, their triggers and expiry indexes, and
// the session reference that only owned events_wait Tasks stored.
const observationAccountingRemoval = `
DROP TRIGGER observation_owner_update;
DROP TRIGGER observation_delete;
DROP TRIGGER observation_insert;
DROP INDEX observation_working_expiry;
DROP INDEX observation_owner_expiry;
DROP TABLE observation_owners;
`

func migrateObservationAccountingRemoval(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, observationAccountingRemoval); err != nil {
		return databaseError(err)
	}
	_, err := tx.ExecContext(ctx, `UPDATE observations SET value=json_remove(value,'$.Session') WHERE json_type(value,'$.Session') IS NOT NULL`)
	return databaseError(err)
}
