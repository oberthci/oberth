package store

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestGenerationReadsReuseSQLAcrossCommits(t *testing.T) {
	s := testStore(t)
	accepted(t, s, "combined-read-caches")
	requireOK(t, s.RecordEvents(t.Context(), []stateport.EventWrite{atomicEvent(s, "combined-bootstrap")}))
	db, meter := meteredReaders(s, true)
	requireOK(t, s.readers.Close())
	s.readers = db
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	var previous int64
	for generation := range 2 {
		event := atomicEvent(s, fmt.Sprint("combined-", generation))
		event.Event.Summary = fmt.Sprint("generation ", generation)
		requireOK(t, s.RecordEvents(t.Context(), []stateport.EventWrite{event}))
		queries := meter.queries.Load()
		for range 100 {
			page, err := s.Events(t.Context(), stateport.EventFilter{Repositories: []string{"origin/team/repo"}, After: 1, Limit: 200})
			requireOK(t, err)
			repos, err := s.RepositoryScope(t.Context(), []string{"origin"})
			requireOK(t, err)
			if len(repos) != 1 || repos[0] != "origin/team/repo" || page.LatestID <= previous || len(page.Events) == 0 || page.Events[len(page.Events)-1].Summary != event.Event.Summary {
				t.Fatal("combined caches returned facts preceding the commit", repos, page)
			}
		}
		if got := meter.queries.Load() - queries; got != 3 {
			t.Fatal("combined viewers repeated raw SQL", got)
		}
		if got := meter.prepares.Load(); got != 3 {
			t.Fatal("new generation prepared warm SQL", got)
		}
		page, err := s.Events(t.Context(), stateport.EventFilter{Repositories: []string{"origin/team/repo"}, After: 1, Limit: 200})
		requireOK(t, err)
		previous = page.LatestID
	}
}
