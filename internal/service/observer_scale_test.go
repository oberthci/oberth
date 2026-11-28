package service

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

// This local SQLite/read trial compares the unshared read path with S1. Each
// independent actor has two identical simultaneous readers. It is not S4's soak.
func BenchmarkObserverScale(b *testing.B) {
	for _, actors := range []int{30, 100} {
		for _, hot := range []bool{false, true} {
			for _, shared := range []bool{false, true} {
				b.Run(fmt.Sprintf("actors%d/hot%t/shared%t", actors, hot, shared), func(b *testing.B) {
					observerScale(b, scaleWorkload{actors, hot, shared})
				})
			}
		}
	}
}

type scaleWorkload struct {
	actors      int
	hot, shared bool
}
type scaleEvents struct {
	EventStore
	queries atomic.Int64
}

func (e *scaleEvents) Events(ctx context.Context, f stateport.EventFilter) (model.EventPage, error) {
	e.queries.Add(1)
	return e.EventStore.Events(ctx, f)
}

type scaleReply struct {
	page    model.EventPage
	err     error
	latency time.Duration
}

type scaleTrial struct {
	service   *Service
	events    *scaleEvents
	subs      []stateport.Subscription
	work      scaleWorkload
	latencies []time.Duration
}

func observerScale(b *testing.B, work scaleWorkload) {
	epoch := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	db, err := store.Create(b.Context(), filepath.Join(b.TempDir(), "state.sqlite"), store.DefaultOptions(func() time.Time { return epoch.Add(b.Elapsed()) }))
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			b.Error(err)
		}
	}()
	events := &scaleEvents{EventStore: db}
	life, cancel := context.WithCancel(b.Context())
	defer cancel()
	s := &Service{ctx: life, cancel: cancel, c: Config{Events: events}}
	defer func() {
		if err := s.Shutdown(b.Context()); err != nil {
			b.Error(err)
		}
	}()
	trial := scaleTrial{service: s, events: events, work: work}
	for i := range work.actors {
		repo := scaleRepository(i, work.hot)
		sub := db.Subscribe(stateport.ChangeScope{Repositories: []string{repo}})
		trial.subs = append(trial.subs, sub)
		defer sub.Close()
	}
	var cursor int64
	b.ResetTimer()
	for i := range b.N {
		started := b.Elapsed()
		err := db.RecordEvents(b.Context(), []stateport.EventWrite{{Dedupe: fmt.Sprint(i), Event: model.AgentEvent{Repo: scaleRepository(0, work.hot), RunID: "observed", Kind: "run.updated"}}})
		if err != nil {
			b.Fatal(err)
		}
		cursor = trial.readWave(b, cursor, started)
	}
	b.StopTimer()
	slices.Sort(trial.latencies)
	b.ReportMetric(float64(trial.latencies[(len(trial.latencies)-1)*95/100])/float64(time.Millisecond), "p95-response-ms")
	b.ReportMetric(float64(events.queries.Load())/float64(b.N), "queries/op")
	reportScaleHistograms(b, db.Metrics())
}

func scaleRepository(i int, hot bool) string {
	if hot {
		i = 0
	}
	return fmt.Sprintf("origin/team/repo%d", i%10)
}

func (trial *scaleTrial) readWave(b *testing.B, cursor int64, started time.Duration) int64 {
	b.Helper()
	replies := make(chan scaleReply, trial.work.actors*2)
	matched := 0
	for i, sub := range trial.subs {
		select {
		case <-sub.C:
			if !trial.work.hot && i%10 != 0 {
				b.Fatal("unrelated actor woke")
			}
			matched++
			a := actor.Actor{Identity: fmt.Sprint("actor-", i), AuthMethod: "uplink", Scope: []string{"origin"}}
			q := stateport.EventFilter{Repositories: []string{scaleRepository(i, trial.work.hot)}, After: cursor, Limit: 200}
			for range 2 {
				go trial.read(b, replies, a, scaleRead{q, started})
			}
		default:
		}
	}
	expected := trial.work.actors / 10
	if trial.work.hot {
		expected = trial.work.actors
	}
	if matched != expected {
		b.Fatal("matching actor missed wake", matched, expected)
	}
	return trial.collect(b, replies, matched*2)
}

func (trial *scaleTrial) collect(b *testing.B, replies <-chan scaleReply, count int) int64 {
	b.Helper()
	var cursor int64
	for range count {
		r := <-replies
		if r.err != nil || len(r.page.Events) != 1 || r.page.Events[0].Repo != scaleRepository(0, trial.work.hot) {
			b.Fatal("event loss or scope contamination", r)
		}
		cursor = r.page.NextAfterID
		trial.latencies = append(trial.latencies, r.latency)
	}
	return cursor
}

type scaleRead struct {
	filter  stateport.EventFilter
	started time.Duration
}

func (trial *scaleTrial) read(b *testing.B, replies chan<- scaleReply, a actor.Actor, q scaleRead) {
	var page model.EventPage
	var err error
	if trial.work.shared {
		page, err = trial.service.sharedEvents(b.Context(), a, q.filter, stateport.ChangeScope{Repositories: q.filter.Repositories})
	} else {
		page, err = trial.events.Events(b.Context(), q.filter)
	}
	replies <- scaleReply{page, err, b.Elapsed() - q.started}
}

func reportScaleHistograms(b *testing.B, metrics string) {
	b.Helper()
	for _, name := range []string{"writer_slot", "sqlite_lock", "event_query", "change_fanout"} {
		prefix := "oberth_" + name + "_seconds"
		var count float64
		for _, line := range strings.Split(metrics, "\n") {
			if strings.HasPrefix(line, prefix+"_count ") {
				count, _ = strconv.ParseFloat(strings.Fields(line)[1], 64)
			}
		}
		for _, line := range strings.Split(metrics, "\n") {
			if !strings.HasPrefix(line, prefix+"_bucket{") {
				continue
			}
			fields := strings.Fields(line)
			n, _ := strconv.ParseFloat(fields[1], 64)
			if n < count*0.95 {
				continue
			}
			bound := strings.TrimSuffix(strings.TrimPrefix(fields[0], prefix+"_bucket{le=\""), "\"}")
			seconds, _ := strconv.ParseFloat(bound, 64)
			b.ReportMetric(seconds*1000, "p95-"+name+"-upper-ms")
			break
		}
	}
}
