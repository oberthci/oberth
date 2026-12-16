package store

import (
	"context"
	"database/sql"
)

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
