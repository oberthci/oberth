package store

import (
	"context"
	"database/sql"
)

// RepositorySSHKey reads the selected public fingerprint, or empty for upstream.
func (s *Store) RepositorySSHKey(ctx context.Context, id int64) (string, error) {
	var fingerprint string
	err := s.readers.QueryRowContext(ctx, `SELECT ssh_key_fingerprint FROM repositories WHERE id=?`, id).Scan(&fingerprint)
	return fingerprint, databaseError(err)
}

// SetRepositorySSHKey atomically records the fingerprint receipt and system audit.
// Explicit key operations also have a service-authorized request audit.
func (s *Store) SetRepositorySSHKey(ctx context.Context, id int64, fingerprint string) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		var canonical, previous string
		if err := tx.QueryRowContext(ctx, `SELECT canonical,ssh_key_fingerprint FROM repositories WHERE id=?`, id).Scan(&canonical, &previous); err != nil {
			return databaseError(err)
		}
		if previous == fingerprint {
			return unchanged{}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE repositories SET ssh_key_fingerprint=? WHERE id=?`, fingerprint, id); err != nil {
			return databaseError(err)
		}
		return s.appendAudit(ctx, tx, mutation{"system", "repository.key.record", "repository", canonical,
			map[string]string{"fingerprint": fingerprint}})
	})
}
