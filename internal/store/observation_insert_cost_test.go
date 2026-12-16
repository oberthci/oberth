package store

import "testing"

func TestObservationInsertWorkAt1024RetainedTasks(t *testing.T) {
	s := sizedObservationStore(t, 4)
	now := s.options.Clock().UTC().Format(timestampFormat)
	for i := range 1024 {
		row := settledObservation(s, "owner", i, "completed")
		row.Tool, row.Session = "events_wait", "watch-session"
		// Seed without admission so the full retained ceiling can be measured.
		_, err := s.writer.ExecContext(t.Context(), `INSERT INTO observations VALUES(?,?,?,?,?,?,?)`, row.ID, row.Owner, row.Status, row.Deadline.UTC().Format(timestampFormat), row.Expires.UTC().Format(timestampFormat), row.Revision, encode(row))
		requireOK(t, err)
		if i != 0 && i != 1023 {
			continue
		}
		for _, query := range []string{observationUsageQuery, observationExpiredOwnerQuery, observationExpiredCountQuery} {
			_, _, steps := holdSQLWork(t, s, query, []any{"owner", now})
			t.Logf("retained=%d VM steps=%d query=%s", i+1, steps, query)
			if steps > 100 {
				t.Errorf("admission visits retained Tasks: %d VM steps", steps)
			}
		}
	}
	// The same production admission queries accept another Task below its cap.
	s.options.RetainedObservationsPerIdentity = new(2048)
	row := budgetObservation(s, "owner", 1024)
	row.Tool, row.Session = "events_wait", "fresh-session"
	requireOK(t, s.InsertObservation(t.Context(), row))
	assertObservationAccounting(t, s)
}
