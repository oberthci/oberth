package store

import (
	"context"
	"database/sql"
	"errors"
	"runtime"
	"testing"
	"testing/synctest"
)

func TestGroupCommitCanceledSQLKeepsNeighbors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		middle := func() error {
			return s.observe(ctx, func(tx *sql.Tx) error {
				if err := groupInsert(ctx, tx, "b"); err != nil {
					return err
				}
				cancel()
				return groupInsert(ctx, tx, "canceled-statement")
			})
		}
		out := finishGroup(t, startGroup(t, p, func() error { return groupMutation(s, "a") }, middle, func() error { return groupMutation(s, "c") }), 3)
		requireOK(t, out[0])
		requireOK(t, out[2])
		if !errors.Is(out[1], context.Canceled) {
			t.Fatal("body SQL lost cancellation", out[1])
		}
		var n int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams WHERE name IN ('b','canceled-statement')`).Scan(&n))
		if n != 0 || p.commits.Load() != 1 {
			t.Fatal("canceled member escaped savepoint", n, p.commits.Load())
		}
	})
}

func TestGroupCommitFinalizerGoexitReleasesOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		ended := make(chan struct{})
		first := func() error {
			defer close(ended)
			return s.groupWrite(t.Context(), func(tx *sql.Tx) error { return groupInsert(t.Context(), tx, "a") }, func() error {
				runtime.Goexit()
				return nil
			})
		}
		// The exiting caller cannot send its normal result. Its deferred
		// completion must still hand ownership to the neighbor.
		out := startGroup(t, p, first, func() error { return groupMutation(s, "b") })
		<-ended
		result := <-out
		if result.index != 1 {
			t.Fatal("exiting caller returned")
		}
		requireOK(t, result.err)
		var n int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams`).Scan(&n))
		if n != 2 || p.commits.Load() != 1 {
			t.Fatal("finalizer exit lost committed neighbors", n, p.commits.Load())
		}
		requireOK(t, groupMutation(s, "next"))
	})
}

func TestGroupCommitSealedFirstCallerCannotAbortPeers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		firstSeal := true
		p.sealed = func() {
			if firstSeal {
				firstSeal = false
				cancel()
			}
		}
		first := func() error {
			return s.observe(ctx, func(tx *sql.Tx) error { return groupInsert(ctx, tx, "a") })
		}
		for _, err := range finishGroup(t, startGroup(t, p, first, func() error { return groupMutation(s, "b") }), 2) {
			requireOK(t, err)
		}
		var n int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM upstreams`).Scan(&n))
		if n != 2 || p.commits.Load() != 1 {
			t.Fatal("first caller owned the shared transaction", n, p.commits.Load())
		}
	})
}

func TestGroupCommitLifecycleAcrossBubbles(t *testing.T) {
	s, p := groupFixture(t)
	for _, id := range []string{"first-bubble", "second-bubble"} {
		synctest.Test(t, func(t *testing.T) {
			requireOK(t, groupMutation(s, id))
		})
	}
	if p.commits.Load() != 2 {
		t.Fatal("writer lifecycle did not survive distinct callers")
	}
	requireOK(t, s.Close())
}
