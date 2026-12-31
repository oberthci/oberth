package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestEventQueriesShareCommittedSnapshots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Store{}
		f := stateport.EventFilter{Repositories: []string{"origin/team/repo"}, Limit: 200}
		var reads atomic.Int64
		release := make(chan struct{})
		read := func(context.Context, stateport.EventFilter) (model.EventPage, error) {
			id := reads.Add(1)
			<-release
			return model.EventPage{Events: []model.AgentEvent{{ID: id, Data: []byte(`{}`), CommitSHA: new("head")}}, NextAfterID: id}, nil
		}
		results := make(chan model.EventPage, 101)
		for range 100 {
			go func() { p, err := s.sharedEventPage(t.Context(), f, read); requireOK(t, err); results <- p }()
		}
		synctest.Wait()
		if n := reads.Load(); n != 1 {
			t.Error("viewer count multiplied raw event queries", n)
		}
		s.eventGeneration.Add(1)
		go func() { p, err := s.sharedEventPage(t.Context(), f, read); requireOK(t, err); results <- p }()
		synctest.Wait()
		if n := reads.Load(); n != 2 {
			t.Error("late join reused a snapshot preceding a commit", n)
		}
		close(release)
		synctest.Wait()
		counts := map[int64]int{}
		for range 101 {
			p := <-results
			counts[p.NextAfterID]++
			if string(p.Events[0].Data) != `{}` || *p.Events[0].CommitSHA != "head" {
				t.Fatal("consumers shared mutable event bytes", p)
			}
			p.Events[0].Data[0] = 'x'
			*p.Events[0].CommitSHA = "changed"
			p.Events[0].ID = -1
		}
		if counts[1] != 100 || counts[2] != 1 {
			t.Fatal("snapshot cursors mixed", counts)
		}
		p, err := s.sharedEventPage(t.Context(), f, read)
		requireOK(t, err)
		if p.NextAfterID != 2 || string(p.Events[0].Data) != `{}` || *p.Events[0].CommitSHA != "head" {
			t.Fatal("committed event snapshot was not retained independently", p)
		}
	})
}

func TestEventQuerySharingIncludesEveryFilter(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*stateport.EventFilter)
	}{
		{"empty scope", func(f *stateport.EventFilter) { f.Repositories = []string{} }},
		{"repository", func(f *stateport.EventFilter) { f.Repositories = []string{"private/team/repo"} }},
		{"upstream", func(f *stateport.EventFilter) { f.Upstreams = []string{"private"} }},
		{"recipient", func(f *stateport.EventFilter) { f.Recipient = "other" }},
		{"agent", func(f *stateport.EventFilter) { f.Agent = "other" }},
		{"actor", func(f *stateport.EventFilter) { f.Actor = "other" }},
		{"run", func(f *stateport.EventFilter) { f.RunIDs = []string{"other"} }},
		{"kind", func(f *stateport.EventFilter) { f.Kinds = []model.EventKind{model.EventRunFinished} }},
		{"ref", func(f *stateport.EventFilter) { f.RefsGlob = []string{"refs/heads/main"} }},
		{"cursor", func(f *stateport.EventFilter) { f.After = 1 }},
		{"upper cursor", func(f *stateport.EventFilter) { f.Through = 10 }},
		{"limit", func(f *stateport.EventFilter) { f.Limit = 1 }},
		{"initial history", func(f *stateport.EventFilter) { f.InitialHistory = true }},
		{"dedupe", func(f *stateport.EventFilter) { f.Dedupe = "notice" }},
		{"held step", func(f *stateport.EventFilter) { f.HeldStep = new("") }},
		{"event time", func(f *stateport.EventFilter) { f.AtOrBefore = time.Unix(1, 0) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &Store{}
				f := stateport.EventFilter{Limit: 200}
				other := f
				tc.change(&other)
				var reads atomic.Int64
				release := make(chan struct{})
				read := func(context.Context, stateport.EventFilter) (model.EventPage, error) {
					reads.Add(1)
					<-release
					return model.EventPage{}, nil
				}
				done := make(chan struct{}, 2)
				for _, filter := range []stateport.EventFilter{f, other} {
					go func() { _, err := s.sharedEventPage(t.Context(), filter, read); requireOK(t, err); done <- struct{}{} }()
				}
				synctest.Wait()
				if n := reads.Load(); n != 2 {
					t.Error("different filters shared a raw snapshot", n)
				}
				close(release)
				<-done
				<-done
			})
		})
	}
}

func TestEventQuerySharingFirstCancellationKeepsOtherBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Store{}
		f := stateport.EventFilter{Limit: 200}
		first, cancel := context.WithCancel(t.Context())
		defer cancel()
		var reads atomic.Int64
		release := make(chan struct{})
		read := func(ctx context.Context, _ stateport.EventFilter) (model.EventPage, error) {
			if reads.Add(1) == 1 {
				<-ctx.Done()
				return model.EventPage{}, databaseError(errors.New("read interrupted"))
			}
			<-release
			return model.EventPage{NextAfterID: 7}, nil
		}
		canceled := make(chan error, 1)
		go func() { _, err := s.sharedEventPage(first, f, read); canceled <- err }()
		synctest.Wait()
		type reply struct {
			page model.EventPage
			err  error
		}
		result := make(chan reply, 1)
		go func() { p, err := s.sharedEventPage(t.Context(), f, read); result <- reply{p, err} }()
		synctest.Wait()
		cancel()
		synctest.Wait()
		if err := <-canceled; !errors.Is(err, context.Canceled) {
			t.Fatal("caller cancellation lost", err)
		}
		if n := reads.Load(); n != 2 {
			t.Error("remaining reader did not reattach with its own budget", n)
		}
		close(release)
		r := <-result
		if r.err != nil || r.page.NextAfterID != 7 {
			t.Fatal("other consumer lost its read", r)
		}
	})
}

func TestCommittedChangesAdvanceRawReadGeneration(t *testing.T) {
	s := testStore(t)
	before := s.eventGeneration.Load()
	e := stateport.EventWrite{Dedupe: "generation-one", Event: model.AgentEvent{Kind: "run.updated", Repo: "origin/team/repo", Summary: "run updated"}}
	requireOK(t, s.RecordEvents(t.Context(), []stateport.EventWrite{e}))
	after := s.eventGeneration.Load()
	if after <= before {
		t.Fatal("committed event did not exclude old raw reads")
	}
	requireOK(t, s.RecordEvents(t.Context(), []stateport.EventWrite{e}))
	if s.eventGeneration.Load() != after {
		t.Fatal("no-op event invalidated raw readers")
	}
	next, conflict := e, e
	next.Dedupe = "rolled-back"
	conflict.Event.Summary = "different fact"
	if err := s.RecordEvents(t.Context(), []stateport.EventWrite{next, conflict}); err == nil {
		t.Fatal("conflicting event committed")
	}
	if s.eventGeneration.Load() != after {
		t.Fatal("rollback invalidated raw readers")
	}
}

func TestCanceledEventReaderOwnsItsFilter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Store{}
		filter := stateport.EventFilter{Repositories: []string{"repo"}, Upstreams: []string{"origin"}, RunIDs: []string{"run"}, Kinds: []model.EventKind{model.EventRunUpdated}, RefsGlob: []string{"ref"}, HeldStep: new("build"), Limit: 200}
		expected := stateport.EventFilter{Repositories: []string{"repo"}, Upstreams: []string{"origin"}, RunIDs: []string{"run"}, Kinds: []model.EventKind{model.EventRunUpdated}, RefsGlob: []string{"ref"}, HeldStep: new("build"), Limit: 200}
		release := make(chan struct{})
		seen := make(chan stateport.EventFilter, 1)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := s.sharedEventPage(ctx, filter, func(_ context.Context, owned stateport.EventFilter) (model.EventPage, error) {
				<-release
				seen <- owned
				return model.EventPage{}, nil
			})
			done <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		filter.Repositories[0], filter.Upstreams[0], filter.RunIDs[0], filter.RefsGlob[0] = "changed", "changed", "changed", "changed"
		filter.Kinds[0] = model.EventRunFinished
		*filter.HeldStep = "other"
		close(release)
		if got := <-seen; !reflect.DeepEqual(got, expected) {
			t.Fatal("canceled reader's filter remained caller-owned", got)
		}
	})
}

func TestSharedStoreReadPanicReturnsErrorToAllJoiners(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Store{}
		var reads atomic.Int64
		release := make(chan struct{})
		read := func(context.Context) ([]string, error) {
			reads.Add(1)
			<-release
			panic("private catalogue fault")
		}
		done := make(chan error, 100)
		for range 100 {
			go func() {
				value, err := sharedStoreRead(t.Context(), &s.repositoryScopes.inflight, "catalogue", read)
				if value != nil {
					t.Error("panicking reader returned catalogue data", value)
				}
				done <- err
			}()
		}
		synctest.Wait()
		if n := reads.Load(); n != 1 {
			t.Error("joiners did not share the panicking reader", n)
		}
		close(release)
		for range 100 {
			err := <-done
			var public *publicerr.Error
			if !errors.As(err, &public) || public.Code() != publicerr.Unavailable || strings.Contains(err.Error(), "private catalogue fault") {
				t.Fatal("panic did not become a safe reader error", err)
			}
		}
		value, err := sharedStoreRead(t.Context(), &s.repositoryScopes.inflight, "catalogue", func(context.Context) ([]string, error) {
			return []string{"origin/team/repo"}, nil
		})
		requireOK(t, err)
		if !reflect.DeepEqual(value, []string{"origin/team/repo"}) {
			t.Fatal("panicking flight prevented the next read", value)
		}
	})
}

func TestCatalogueReaderPanicReturnsError(t *testing.T) {
	// An absent ordinary reader pool panics after the real version check.
	s := testStore(t)
	requireOK(t, s.readers.Close())
	s.readers = nil
	value, err := s.RepositoryScope(t.Context(), []string{"origin"})
	var public *publicerr.Error
	if value != nil || !errors.As(err, &public) || public.Code() != publicerr.Unavailable {
		t.Fatal("catalogue reader panic escaped its flight", value, err)
	}
}
