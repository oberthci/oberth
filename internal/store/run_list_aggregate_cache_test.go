package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestAggregateFactsKeepLiveHoldsAndDetachedAnswers(t *testing.T) {
	s := testStore(t)
	seedUncachedRunList(t, s, 173)
	cutoff := time.Date(2026, 11, 16, 23, 0, 0, 0, time.UTC)
	for _, view := range []string{"all", "running", "held", "failed-today", "passed-today"} {
		f := uncachedRunListFilters()[0].filter
		f.View = view
		for _, hold := range []bool{false, true, false} {
			calls := 0
			observe := func(stateport.Run) bool { calls++; return hold }
			got, err := s.ReadRunList(t.Context(), f, &cutoff, observe)
			requireOK(t, err)
			if calls == 0 {
				t.Fatal("cached facts suppressed live observation", view)
			}
			want, err := s.readRunList(t.Context(), runListRead{filter: f, observe: stateport.RunListHoldObserver(&cutoff, observe)})
			requireOK(t, err)
			if encode(got) != encode(want) {
				t.Fatalf("view=%s held=%t\ngot %s\nwant %s", view, hold, encode(got), encode(want))
			}
			got.Counts.Views["all"] = -100
			got.Counts.Repositories["invented/repository"] = -100
			if len(got.Suggestions.Repos) > 0 {
				got.Suggestions.Repos[0] = "detached"
			}
			if len(got.Suggestions.Agents) > 0 {
				got.Suggestions.Agents[0] = "detached"
			}
		}
	}
}
