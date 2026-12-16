package store

import (
	"context"
	"database/sql"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestGroupCommitLastWaiterCancellation(t *testing.T) {
	for _, beforePark := range []bool{false, true} {
		t.Run(map[bool]string{false: "after-park", true: "before-park"}[beforePark], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkGroupLastWaiterCancellation(t, beforePark)
			})
		})
	}
}

func TestGroupCommitCancellationBeforeAndAfterSeal(t *testing.T) {
	for _, sealed := range []bool{false, true} {
		t.Run(map[bool]string{false: "before-seal", true: "after-seal"}[sealed], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkGroupCancellationBeforeAndAfterSeal(t, sealed)
			})
		})
	}
}

func TestGroupCommitLateArrivalsStartAnotherScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		aReady, aResume, bReady, bResume := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
		var first, second, late *sql.Tx
		out := make(chan error, 3)
		go func() {
			out <- s.observe(t.Context(), func(tx *sql.Tx) error { first = tx; close(aReady); <-aResume; return groupInsert(t.Context(), tx, "a") })
		}()
		<-aReady
		go func() {
			out <- s.observe(t.Context(), func(tx *sql.Tx) error {
				second = tx
				close(bReady)
				<-bResume
				return groupInsert(t.Context(), tx, "b")
			})
		}()
		synctest.Wait()
		close(aResume)
		<-bReady
		go func() {
			out <- s.observe(t.Context(), func(tx *sql.Tx) error { late = tx; return groupInsert(t.Context(), tx, "c") })
		}()
		synctest.Wait()
		close(bResume)
		for range 3 {
			requireOK(t, <-out)
		}
		if first != second || first == late || p.commits.Load() != 2 {
			t.Fatal("arrival extended frozen cohort", p.commits.Load())
		}
		// No partner, timer or future request is required for a solo scope.
		requireOK(t, groupMutation(s, "solo"))
		if p.commits.Load() != 3 {
			t.Fatal("solo call did not complete immediately")
		}
	})
}

func TestGroupCommitExclusivePathsWaitForFinalization(t *testing.T) {
	for _, kind := range []string{"accounting", "rollback-check", "temp-cleanup"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkGroupExclusivePathsWaitForFinalization(t, kind)
			})
		})
	}
}

func TestGroupCommitCloseDrainsFinalization(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		committing, release, finalizing, finish := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
		p.before = func() error { close(committing); <-release; return nil }
		calls := startGroup(t, p, func() error {
			return s.groupWrite(t.Context(), func(tx *sql.Tx) error { return groupInsert(t.Context(), tx, "a") }, func() error { close(finalizing); <-finish; return nil })
		}, func() error { return groupMutation(s, "b") })
		<-committing
		closed := make(chan error, 1)
		go func() { closed <- s.Close() }()
		synctest.Wait()
		select {
		case <-closed:
			t.Fatal("Close returned with physical COMMIT pending")
		default:
		}
		var invoked bool
		err := s.observe(t.Context(), func(*sql.Tx) error { invoked = true; return nil })
		if err == nil || invoked {
			t.Fatal("Close did not stop admission", err)
		}
		close(release)
		<-finalizing
		synctest.Wait()
		select {
		case <-closed:
			t.Fatal("Close returned before ordered finalization")
		default:
		}
		close(finish)
		for _, err := range finishGroup(t, calls, 2) {
			requireOK(t, err)
		}
		requireOK(t, <-closed)
	})
}

func TestGroupCommitCloseDrainsQueuedCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := groupFixture(t)
		execute(t, s.writer, `CREATE TEMP TABLE import_close(value INTEGER)`)
		body, resume, finalizing, release := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
		result := make(chan error, 1)
		cleanup := make(chan error, 1)
		closed := make(chan error, 1)
		go func() {
			result <- s.groupWrite(t.Context(), func(tx *sql.Tx) error { close(body); <-resume; return groupInsert(t.Context(), tx, "a") }, func() error { close(finalizing); <-release; return nil })
		}()
		<-body
		go func() { cleanup <- s.dropImportStage(t.Context(), "temp.import_close") }()
		synctest.Wait()
		close(resume)
		<-finalizing
		go func() { closed <- s.Close() }()
		synctest.Wait()
		close(release)
		requireOK(t, <-result)
		requireOK(t, <-cleanup)
		requireOK(t, <-closed)
	})
}

func TestGroupCommitPanicAndGoexitReleaseOwnership(t *testing.T) {
	for _, exit := range []bool{false, true} {
		t.Run(map[bool]string{false: "panic", true: "goexit"}[exit], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkGroupPanicAndGoexitReleaseOwnership(t, exit)
			})
		})
	}
}

func TestGroupCommitCountsScopeThroughFinalization(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		checkGroupCountsScopeThroughFinalization(t)
	})
}

func checkGroupLastWaiterCancellation(t *testing.T, beforePark bool) {
	s, p := groupFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m, err := s.beginMember(t.Context())
	requireOK(t, err)
	requireOK(t, m.open())
	requireOK(t, groupInsert(t.Context(), m.group.tx, "a"))
	pending := make(chan error, 1)
	var called atomic.Bool
	var registration *writeWait
	if beforePark {
		go func() { pending <- s.observe(ctx, func(*sql.Tx) error { called.Store(true); return nil }) }()
		synctest.Wait()
	} else {
		// Model a caller preempted after registration, before it can
		// enter the channel select. No future arrival may be needed.
		registration, err = s.registerWrite(ctx, false)
		requireOK(t, err)
	}
	m.err = m.retain(nil)
	if m.group.freeze() {
		t.Fatal("waiter missing from cutoff")
	}
	if beforePark {
		// Preemption after deciding to yield, before yielding/parking.
		cancel()
		synctest.Wait()
		s.writeState.mu.Lock()
		latched := m.group.closeNeeded
		s.writeState.mu.Unlock()
		if !latched || len(m.group.wake) != 1 {
			t.Error("last waiter lost close wake before recipient parked")
		}
	}
	<-s.writes
	if !beforePark {
		go func() {
			synctest.Wait()
			cancel()
			registration.finish()
			pending <- refuse(locked, ctx.Err())
		}()
	}
	m.awaitTurn()
	m.complete()
	if err = <-pending; !errors.Is(err, context.Canceled) {
		t.Fatal("pending caller lost cancellation", err)
	}
	if called.Load() || p.commits.Load() != 1 {
		t.Fatal("canceled body ran or cohort stranded", called.Load(), p.commits.Load())
	}
	requireOK(t, groupMutation(s, "next"))
}

func checkGroupCancellationBeforeAndAfterSeal(t *testing.T, sealed bool) {
	s, p := groupFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if sealed {
		var releases int
		p.sealed = func() {
			releases++
			if releases == 2 {
				cancel()
			}
		}
	}
	middle := func() error {
		return s.observe(ctx, func(tx *sql.Tx) error {
			err := groupInsert(ctx, tx, "b")
			if !sealed {
				cancel()
			}
			return err
		})
	}
	out := finishGroup(t, startGroup(t, p, func() error { return groupMutation(s, "a") }, middle, func() error { return groupMutation(s, "c") }), 3)
	requireOK(t, out[0])
	requireOK(t, out[2])
	if sealed {
		requireOK(t, out[1])
	} else if !errors.Is(out[1], context.Canceled) {
		t.Fatal("pre-seal cancellation lost", out[1])
	}
	var n int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams`).Scan(&n))
	want := 2
	if sealed {
		want = 3
	}
	if n != want || p.commits.Load() != 1 {
		t.Fatal("wrong cancellation outcome", n, p.commits.Load())
	}
}

func checkGroupExclusivePathsWaitForFinalization(t *testing.T, kind string) {
	s, p := groupFixture(t)
	repo := atomicRepository(t, s)
	execute(t, s.writer, `CREATE TEMP TABLE import_boundary(value INTEGER)`)
	p.commits.Store(0)
	p.begins.Store(0)
	body, resume, finalizing, release := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	a := make(chan error, 1)
	exclusive := make(chan error, 1)
	go func() {
		a <- s.groupWrite(t.Context(), func(tx *sql.Tx) error { close(body); <-resume; return groupInsert(t.Context(), tx, "a") }, func() error { close(finalizing); <-release; return nil })
	}()
	<-body
	go func() {
		switch kind {
		case "accounting":
			exclusive <- s.touchUses(t.Context(), nil)
		case "rollback-check":
			exclusive <- s.CheckRepositoryRemoval(t.Context(), repo.ID)
		case "temp-cleanup":
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			exclusive <- s.dropImportStage(ctx, "temp.import_boundary")
		}
	}()
	synctest.Wait()
	close(resume)
	<-finalizing
	synctest.Wait()
	if p.begins.Load() != 1 {
		t.Fatal("exclusive operation entered before prior finalization", p.begins.Load())
	}
	select {
	case <-exclusive:
		t.Fatal("exclusive result overtook predecessor")
	default:
	}
	close(release)
	requireOK(t, <-a)
	requireOK(t, <-exclusive)
	wantBegins, wantCommits := int64(2), int64(1)
	if kind == "accounting" {
		wantCommits = 2
	}
	if kind == "temp-cleanup" {
		wantBegins = 1
	}
	if p.begins.Load() != wantBegins || p.commits.Load() != wantCommits {
		t.Fatal("manual path joined the cohort", p.begins.Load(), p.commits.Load())
	}
	_, err := s.Repository(t.Context(), repo.Canonical, nil)
	requireOK(t, err)
}

func checkGroupPanicAndGoexitReleaseOwnership(t *testing.T, exit bool) {
	s, p := groupFixture(t)
	entered, resume := make(chan struct{}), make(chan struct{})
	first := true
	p.member = func() {
		if first {
			first = false
			close(entered)
			<-resume
		}
	}
	ended := make(chan struct{})
	neighbor := make(chan error, 1)
	var recovered any
	go func() {
		defer close(ended)
		defer func() { recovered = recover() }()
		_ = s.observe(t.Context(), func(tx *sql.Tx) error {
			if err := groupInsert(t.Context(), tx, "a"); err != nil {
				return err
			}
			if exit {
				runtime.Goexit()
			}
			panic("body panic")
		})
	}()
	<-entered
	go func() { neighbor <- groupMutation(s, "b") }()
	synctest.Wait()
	close(resume)
	<-ended
	requireOK(t, <-neighbor)
	if !exit && recovered != "body panic" {
		t.Fatal("panic lost or ran on a neighbor", recovered)
	}
	var n int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams WHERE name='a'`).Scan(&n))
	if n != 0 || p.commits.Load() != 1 {
		t.Fatal("panic scope retained SQL or stranded cohort", n, p.commits.Load())
	}
	requireOK(t, groupMutation(s, "next"))
}

func checkGroupCountsScopeThroughFinalization(t *testing.T) {
	s, p := groupFixture(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	var order []string
	call := func(id string, advance time.Duration) func() error {
		return func() error {
			return s.groupWrite(t.Context(), func(tx *sql.Tx) error {
				if id == "a" {
					for i := range 300 {
						s.noteChange(stateport.Change{Upstream: "hint-" + strconv.Itoa(i)})
					}
				}
				s.noteChange(stateport.Change{Upstream: id})
				return groupInsert(t.Context(), tx, id)
			}, func() error {
				checkGroupFinalizerHints(t, s, id)
				order = append(order, id)
				now = now.Add(advance)
				s.publishChanges()
				return nil
			})
		}
	}
	out := finishGroup(t, startGroup(t, p, call("a", time.Second), call("b", 2*time.Second)), 2)
	for _, err := range out {
		requireOK(t, err)
	}
	if strings.Join(order, ",") != "a,b" || !strings.Contains(s.Metrics(), "oberth_transaction_seconds_count 1\n") || !strings.Contains(s.Metrics(), "oberth_transaction_seconds_sum 3\n") {
		t.Fatal("scope metric excluded finalizers or duplicated members", order, s.Metrics())
	}
}

func checkGroupFinalizerHints(t *testing.T, s *Store, id string) {
	if id == "a" {
		if len(s.pendingChanges) != 1 {
			t.Error("broadcast hint bound lost", len(s.pendingChanges))
		}
		if _, ok := s.pendingChanges[stateport.Change{Broadcast: true}]; !ok {
			t.Error("missing bounded broadcast")
		}
	} else if len(s.pendingChanges) != 1 {
		t.Error("previous member leaked hints")
	}
}
