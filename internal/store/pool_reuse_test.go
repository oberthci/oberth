package store

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestReaderBurstsReuseConnectionsAndSeeCommits(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	for _, p := range []struct {
		name string
		db   *sql.DB
		size int
	}{
		{"ordinary", s.readers, 8}, {"authority", s.authReaders, 4},
		{"audit", s.auditReaders, 2}, {"readiness", s.readiness, 1}, {"idle", s.idle, 1},
	} {
		t.Run(p.name, func(t *testing.T) {
			var count int
			requireOK(t, p.db.QueryRowContext(t.Context(), "SELECT count(*) FROM events").Scan(&count))
			for wave := range 2 {
				checkReaderBurst(t, p.db, p.size, count+wave)
				requireOK(t, s.RecordEvents(t.Context(), []stateport.EventWrite{{
					Dedupe: fmt.Sprintf("pool:%s:%d", p.name, wave),
					Event:  model.AgentEvent{Kind: "run.updated", Repo: "origin/team/repo", Summary: "run updated"},
				}}))
			}
		})
	}
}

func checkReaderBurst(t *testing.T, db *sql.DB, size, want int) {
	t.Helper()
	closed := db.Stats().MaxIdleClosed
	conns := make([]*sql.Conn, 0, size)
	for range size {
		c, err := db.Conn(t.Context())
		requireOK(t, err)
		conns = append(conns, c)
		var got int
		requireOK(t, c.QueryRowContext(t.Context(), "SELECT count(*) FROM events").Scan(&got))
		if got != want {
			t.Fatal("reused reader missed a committed event", got, want)
		}
	}
	for _, c := range conns {
		requireOK(t, c.Close())
	}
	stats := db.Stats()
	if stats.MaxOpenConnections != size || stats.Idle != size || stats.MaxIdleClosed != closed {
		t.Fatalf("live reader burst discarded bounded connections: %+v", stats)
	}
}
