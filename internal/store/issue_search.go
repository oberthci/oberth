package store

import "context"

// Search text stays in SQLite. Retain only matching IDs for this list's snapshot.
func (l *issueList) readSearchMatches(ctx context.Context) error {
	if l.filter.Query == "" {
		return nil
	}
	rows, err := l.tx.QueryContext(ctx, `SELECT id FROM (`+l.set+`)`, l.args...)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	l.searchMatches = map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return databaseError(err)
		}
		l.searchMatches[id] = true
	}
	return databaseError(rows.Err())
}
