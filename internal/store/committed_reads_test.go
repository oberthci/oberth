package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestCommittedRunReadsReuseFactsAndStayFresh(t *testing.T) {
	s, r := assistFixture(t)
	q := cycleIntent(r, "build", 1)
	cycleWriteForTest(t, s, "worker", q)
	p := probeQueries(t, s)
	filter := stateport.RunFilter{Repositories: []string{r.Repo}, Limit: 3}
	read := func() {
		t.Helper()
		page, e := s.Runs(t.Context(), filter)
		requireOK(t, e)
		raw, e := s.readRuns(t.Context(), filter)
		requireOK(t, e)
		if encode(page) != encode(raw) {
			t.Fatal("cached run page changed durable answers")
		}
	}
	read()
	p.take()
	_, e := s.Runs(t.Context(), filter)
	requireOK(t, e)
	if queries := p.take(); len(queries) != 0 {
		t.Fatal("unchanged durable facts were queried again", queries)
	}
	// A direct writer commit deliberately bypasses notification hints.
	_, e = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.detail','new local detail') WHERE id=?`, r.ID)
	requireOK(t, e)
	read()
	// Another SQLite connection models an unaudited external process commit.
	db, e := sql.Open("sqlite", "file:"+s.path+"?mode=rw")
	requireOK(t, e)
	defer func() { requireOK(t, db.Close()) }()
	_, e = db.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.detail','external detail') WHERE id=?`, r.ID)
	requireOK(t, e)

	read()
	// Mutable result fields cannot corrupt subsequent readers.
	page, e := s.Runs(t.Context(), filter)
	requireOK(t, e)
	*page[0].CommitSHA = "mutated"
	page[0].Detail = "mutated"
	read()
	// Equal-version connection replacement is covered by the deciding
	// TestReadGenerationConnectionReplacement external-commit test.
}

func TestCommittedRunReadsBindSelectionAndFailure(t *testing.T) {
	s, r := assistFixture(t)
	for _, filter := range []stateport.RunFilter{
		{Limit: 3}, {Limit: 1}, {Repositories: []string{}, Limit: 3},
		{CommitSHA: *r.CommitSHA, Limit: 3}, {CommitSHA: "ffffffffffffffffffffffffffffffffffffffff", Limit: 3},
		{Repositories: []string{"hidden/team/repo"}, Limit: 3}, {Status: "passed", Limit: 3},
		{Before: r.Sequence, Limit: 3}, {Cursor: r.ID, Limit: 3}, {Ref: "refs/heads/other", Limit: 3},
		{Latest: true, Limit: 3}, {LatestRepository: true, Limit: 3},
	} {
		page, e := s.Runs(t.Context(), filter)
		requireOK(t, e)
		raw, e := s.readRuns(t.Context(), filter)
		requireOK(t, e)
		if encode(page) != encode(raw) {
			t.Fatal("cached selection leaked another page", filter)
		}
	}
	_, e := s.RunState(t.Context(), "missing")
	if e == nil {
		t.Fatal("missing state succeeded")
	}
	_, e = s.RunState(t.Context(), r.ID)
	requireOK(t, e)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := s.RunState(ctx, r.ID); !errors.Is(e, context.Canceled) {
		t.Fatal("state read ignored cancellation", e)
	}
	requireOK(t, s.idle.Close())
	if _, e := s.Runs(t.Context(), stateport.RunFilter{Limit: 3}); e == nil {
		t.Fatal("failed version check served cached page")
	}
}

func TestCommittedRunWorkingSetsAreBounded(t *testing.T) {
	s := testStore(t)
	for _, large := range []bool{false, true} {
		cache := &generationReads[string]{entryLimit: committedReadEntries}
		calls := 0
		payload := "small"
		if large {
			payload = strings.Repeat("x", generationReadBytes)
		}
		for i := 0; i < committedReadEntries+3; i++ {
			_, e := cache.readCommitted(t.Context(), s, fmt.Sprint(i), func(context.Context) (string, int, error) { calls++; return payload, len(payload), nil })
			requireOK(t, e)
		}
		if len(cache.values) > committedReadEntries || cache.bytes > generationReadBytes {
			t.Fatal("raw working set exceeded its bound")
		}
		if large && len(cache.values) != 0 {
			t.Fatal("oversized raw projection was retained")
		}
		if calls != committedReadEntries+3 {
			t.Fatal("different selections were conflated")
		}
	}
}

func TestPaginationBypassesCommittedRunWorkingSet(t *testing.T) {
	s, r := assistFixture(t)
	filter := stateport.RunFilter{Limit: 3}
	_, err := s.Runs(t.Context(), filter)
	requireOK(t, err)
	entries, bytes := len(s.runPages.values), s.runPages.bytes
	for _, page := range []stateport.RunFilter{{Limit: 3, Before: r.Sequence}, {Limit: 3, Cursor: r.ID}} {
		for range 2 {
			_, err := s.Runs(t.Context(), page)
			requireOK(t, err)
		}
	}
	if len(s.runPages.values) != entries || s.runPages.bytes != bytes {
		t.Fatal("one-off pagination filled the panel working set")
	}
	// An uncached page must also work if the cache's version connection is gone.
	requireOK(t, s.idle.Close())
	_, err = s.Runs(t.Context(), stateport.RunFilter{Limit: 3, Before: r.Sequence})
	requireOK(t, err)
}

func TestWaitAndAssistanceReadsHaveNoCommittedWorkingSet(t *testing.T) {
	s, r := assistFixture(t)
	// The removed caches must neither validate data_version nor retain projections.
	requireOK(t, s.idle.Close())
	for range 2 {
		_, err := s.RunState(t.Context(), r.ID)
		requireOK(t, err)
		_, err = s.AssistHistory(t.Context(), r.ID, 0, 50)
		requireOK(t, err)
	}
}

func TestCommittedRunPageEstimateRejectsOversizedPayload(t *testing.T) {
	s, r := assistFixture(t)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.detail',?) WHERE id=?`, strings.Repeat("x", generationReadBytes), r.ID)
	requireOK(t, err)
	rows, err := s.Runs(t.Context(), stateport.RunFilter{Limit: 3})
	requireOK(t, err)
	if len(rows) == 0 || len(s.runPages.values) != 0 {
		t.Fatal("oversized run page was retained")
	}
}
