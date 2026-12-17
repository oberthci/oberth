package store

import (
	"context"
	"database/sql"
)

// Old command strings are expired advice, not historical hold evidence. Retire
// them at upgrade rather than teaching event readers a second command format.
func migrateEventAdvice(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
UPDATE events SET value=json_remove(value,'$.next_command')
 WHERE json_type(value,'$.next_command')='text';
UPDATE events SET value=json_remove(value,'$.data.first_command')
 WHERE kind IN ('run.held','run.hold_ended') AND json_type(value,'$.data.first_command')='text';`)
	return err
}
