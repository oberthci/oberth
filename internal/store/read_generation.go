package store

import (
	"context"
	"database/sql/driver"
)

type readVersion struct {
	connection driver.Conn
	value      int64
}

// data_version observes commits from every other database connection, including
// other processes. Its values are comparable only on the same connection.
func (s *Store) refreshReadGeneration(ctx context.Context) error {
	conn, err := s.idle.Conn(ctx)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = conn.Close() }()
	var version int64
	if err := conn.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&version); err != nil {
		return databaseError(err)
	}
	var physical driver.Conn
	if err := conn.Raw(func(raw any) error { physical = raw.(driver.Conn); return nil }); err != nil {
		return databaseError(err)
	}
	// The existing one-connection idle pool serializes observations. Keep its
	// lease through comparison; replacing the connection also invalidates data.
	if s.readVersion.connection != physical || s.readVersion.value != version {
		s.readVersion = readVersion{connection: physical, value: version}
		s.eventGeneration.Add(1)
	}
	return nil
}
