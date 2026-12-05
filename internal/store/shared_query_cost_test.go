package store

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestLiveViewersShareRawQueries(t *testing.T) {
	for _, kind := range []string{"events", "catalogue"} {
		t.Run(kind, func(t *testing.T) {
			checkLiveViewerQueries(t, kind)
		})
	}
}

func checkLiveViewerQueries(t *testing.T, kind string) {
	t.Helper()
	s := testStore(t)
	accepted(t, s, "query-cost")
	p := probeQueries(t, s)
	s.readers.SetMaxOpenConns(1)
	held, err := s.readers.Conn(t.Context())
	requireOK(t, err)
	waits := s.readers.Stats().WaitCount
	read := func(ctx context.Context) error {
		if kind == "catalogue" {
			_, err := s.RepositoryScope(ctx, []string{"origin"})
			return err
		}
		_, err := s.Events(ctx, stateport.EventFilter{Repositories: []string{"origin/team/repo"}, After: 1, Limit: 200})
		return err
	}
	synctest.Test(t, func(t *testing.T) {
		done := make(chan error, 100)
		for range 100 {
			go func() { done <- read(t.Context()) }()
		}
		synctest.Wait()
		if got := s.readers.Stats().WaitCount - waits; got != 1 {
			t.Error("viewers queued duplicate durable reads", got)
		}
		requireOK(t, held.Close())
		for range 100 {
			requireOK(t, <-done)
		}
	})
	want := 1
	if kind == "catalogue" {
		want = 1
	}
	if queries := p.take(); len(queries) != want {
		t.Fatal("raw query count multiplied by viewer count", len(queries), fmt.Sprint(queries))
	}
	// HTTP viewers need not overlap: each completed call in this committed
	// generation reuses only raw facts, independently of its authorization call.
	for range 100 {
		requireOK(t, read(t.Context()))
	}
	if got := len(p.take()); got != 0 {
		t.Fatal("staggered viewers repeated raw queries", got)
	}
	requireOK(t, s.RecordEvents(t.Context(), []stateport.EventWrite{atomicEvent(s, "next-generation")}))
	for range 100 {
		requireOK(t, read(t.Context()))
	}
	if got := len(p.take()); got != want {
		t.Fatal("committed generation did not get exactly one raw read", got, want)
	}
}

func TestCatalogueChangeExcludesLateJoins(t *testing.T) {
	s := testStore(t)
	accepted(t, s, "scope-generation")
	probeQueries(t, s)
	s.readers.SetMaxOpenConns(1)
	held, err := s.readers.Conn(t.Context())
	requireOK(t, err)
	waits := s.readers.Stats().WaitCount
	synctest.Test(t, func(t *testing.T) {
		done := make(chan error, 2)
		read := func() { _, err := s.RepositoryScope(t.Context(), []string{"origin"}); done <- err }
		go read()
		synctest.Wait()
		_, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, "origin/team/added")
		requireOK(t, err)
		go read()
		synctest.Wait()
		if got := s.readers.Stats().WaitCount - waits; got != 2 {
			t.Error("catalogue change joined an older scope read", got)
		}
		requireOK(t, held.Close())
		requireOK(t, <-done)
		requireOK(t, <-done)
	})
}

func TestCatalogueSharingSeparatesUpstreams(t *testing.T) {
	s := testStore(t)
	for _, upstream := range []string{"origin", "private"} {
		requireOK(t, s.RegisterUpstream(t.Context(), stateport.Action{Actor: "operator"}, stateport.Upstream{Name: upstream, Org: upstream + "-team", Kind: "git", BaseURL: "https://oberth.ci", KeyName: "source"}))
		_, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, upstream+"/"+upstream+"-team/repo")
		requireOK(t, err)
	}
	s.readers.SetMaxOpenConns(1)
	held, err := s.readers.Conn(t.Context())
	requireOK(t, err)
	defer func() { _ = held.Close() }()
	waits := s.readers.Stats().WaitCount
	synctest.Test(t, func(t *testing.T) {
		type reply struct {
			upstream string
			repos    []string
			err      error
		}
		done := make(chan reply, 2)
		for _, upstream := range []string{"origin", "private"} {
			go func() {
				repos, err := s.RepositoryScope(t.Context(), []string{upstream})
				done <- reply{upstream, repos, err}
			}()
		}
		synctest.Wait()
		if got := s.readers.Stats().WaitCount - waits; got != 2 {
			t.Error("different upstreams shared a catalogue read", got)
		}
		requireOK(t, held.Close())
		for range 2 {
			r := <-done
			requireOK(t, r.err)
			if !slices.Equal(r.repos, []string{r.upstream + "/" + r.upstream + "-team/repo"}) {
				t.Error("catalogue read crossed upstream scope", r.upstream, r.repos)
			}
		}
	})
}

func TestCatalogueCompletedSnapshotsDetachResults(t *testing.T) {
	s := testStore(t)
	accepted(t, s, "catalogue-copies")
	first, err := s.RepositoryScope(t.Context(), []string{"origin"})
	requireOK(t, err)
	if len(first) != 1 {
		t.Fatal("catalogue fixture did not resolve", first)
	}
	first[0] = "changed"
	second, err := s.RepositoryScope(t.Context(), []string{"origin"})
	requireOK(t, err)
	if !slices.Equal(second, []string{"origin/team/repo"}) {
		t.Fatal("consumer mutated the retained catalogue snapshot", second)
	}
}
