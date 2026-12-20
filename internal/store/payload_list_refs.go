package store

import (
	"context"
	"database/sql"
)

// The primary payload record can span overflow pages even for an existence
// seek. Keep the list's ref and presence in a separate, compact record.
// SQL NULL marks an exceptional value for the original reader to interpret.
// A JSONB array preserves the SQL type and represents an absent ref as [null].
// The cap fits a public branch ref and keeps unusual historical values compact.
const selectPayloadListRefs = `SELECT digest, CASE WHEN length(ref)<=896 THEN ref END
FROM (SELECT digest, CASE WHEN json_valid(` + runExportJSON + `,10)
 THEN jsonb_array(` + runExportDefaultRef + `) END AS ref FROM `

const payloadListRefsSchema = `
CREATE TABLE payload_list_refs(
 digest TEXT PRIMARY KEY REFERENCES payloads(digest),
 default_ref BLOB
) WITHOUT ROWID;
CREATE TRIGGER payload_list_ref_insert AFTER INSERT ON payloads BEGIN
 INSERT INTO payload_list_refs ` + selectPayloadListRefs + `(SELECT NEW.digest AS digest,NEW.value AS value) AS payloads);
END;
`

func migratePayloadListRefs(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, payloadListRefsSchema+`INSERT INTO payload_list_refs `+selectPayloadListRefs+`payloads);`)
	return err
}
