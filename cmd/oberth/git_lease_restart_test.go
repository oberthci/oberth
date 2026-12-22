package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/sshserver"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"k8s.io/utils/clock"
	clocktesting "k8s.io/utils/clock/testing"
)

// The review reproduction: 48, 48, then 32 admitted fetches, with a crash between
// batches. Reopening includes the server's exclusive-ownership startup boundary.
func TestGitRestartAdmitsAtLeaseTTL(t *testing.T) {
	f := newGitLeaseRestartFixture(t)
	start := f.clock.Now()
	for _, n := range []int{48, 48, 32} {
		transfer, cancel := context.WithDeadline(t.Context(), f.clock.Now().Add(30*time.Minute))
		for range n {
			f.admit(t, transfer) // Deliberately omit the SSH End callback on process loss.
		}
		cancel()
		f.restart(t)
	}
	f.clock.Step(stateport.AgentLeaseTTL)
	for _, delay := range []time.Duration{0, 12 * time.Minute} {
		f.clock.Step(delay)
		rows, err := f.db.LiveAgentLeases(t.Context(), f.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := f.owner().bookGitLease(t.Context(), f.identity, gitport.AgentLeaseRequest{})
		t.Logf("since last admission %v, live Git rows %d, booking error %v", f.clock.Now().Sub(start.Add(2*time.Minute)), len(rows), err)
		if err != nil {
			t.Error("idle uplink should accept a new fetch")
		} else {
			fresh.End()
		}
	}
}

func TestGitLiveTransferSurvivesTTLAndIndependentOpen(t *testing.T) {
	f := newGitLeaseRestartFixture(t)
	deadline := f.clock.Now().Add(30 * time.Minute)
	transfer, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	lease := f.admit(t, transfer)
	defer lease.End()
	reader, err := store.Open(t.Context(), f.path, store.DefaultOptions(f.clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	// A second startup which did not gain Git ownership must not shorten the lease.
	exerciseGitLeaseStartup(t, f.owner().c, errors.New("Git ownership unavailable"))
	f.clock.Step(stateport.AgentLeaseTTL + time.Minute)
	rows, err := reader.LiveAgentLeases(t.Context(), f.clock.Now())
	if err != nil || len(rows) != 1 || !rows[0].ExpiresAt.Equal(deadline) {
		t.Fatalf("live transfer lost its deadline: %d rows, %v", len(rows), err)
	}
	f.clock.Step(deadline.Sub(f.clock.Now()) - time.Nanosecond)
	rows, err = reader.LiveAgentLeases(t.Context(), f.clock.Now())
	if err != nil || len(rows) != 1 {
		t.Fatalf("transfer disappeared before its deadline: %d rows, %v", len(rows), err)
	}
	f.clock.Step(time.Nanosecond)
	rows, err = reader.LiveAgentLeases(t.Context(), f.clock.Now())
	if err != nil || len(rows) != 0 {
		t.Fatalf("transfer outlived its deadline: %d rows, %v", len(rows), err)
	}
}

type gitLeaseRestartFixture struct {
	clock    *clocktesting.FakeClock
	path     string
	db       *store.Store
	identity sshserver.Identity
}

func newGitLeaseRestartFixture(t *testing.T) *gitLeaseRestartFixture {
	t.Helper()
	f := &gitLeaseRestartFixture{clock: clocktesting.NewFakeClock(clock.RealClock{}.Now()), path: filepath.Join(t.TempDir(), "state.db")}
	f.open(t)
	t.Cleanup(func() {
		if f.db != nil {
			_ = f.db.Close()
		}
	})
	key := stateport.Key{Identity: "person", Kind: "agent", ParkOnPush: true, Scope: []string{"origin"}, Fingerprint: "fixture-public-key"}
	if err := f.db.RegisterKey(t.Context(), stateport.Action{Actor: "operator"}, key); err != nil {
		t.Fatal(err)
	}
	f.identity = sshserver.Identity{Actor: key.Identity, Fingerprint: key.Fingerprint}
	return f
}

func (f *gitLeaseRestartFixture) owner() *serverOwners {
	return &serverOwners{c: &composition{store: f.db, clock: serverClock{Now: f.clock.Now}}}
}

func (f *gitLeaseRestartFixture) admit(t *testing.T, ctx context.Context) sshserver.AgentLease {
	t.Helper()
	lease, err := f.owner().bookGitLease(ctx, f.identity, gitport.AgentLeaseRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = lease.Admit(ctx, sshserver.Command{Service: "git-upload-pack", Repository: gittest.Repository}); err != nil {
		t.Fatal(err)
	}
	return lease
}

func (f *gitLeaseRestartFixture) open(t *testing.T) {
	t.Helper()
	var err error
	f.db, err = openDatabase(t.Context(), f.path, store.DefaultOptions(f.clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	exerciseGitLeaseStartup(t, f.owner().c, nil)
}

func (f *gitLeaseRestartFixture) restart(t *testing.T) {
	t.Helper()
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	f.db = nil
	f.clock.Step(time.Minute)
	f.open(t)
}

// Stop after the ownership boundary, before unrelated native/server construction.
// This also exercises the refusal path before exclusive ownership is obtained.
func exerciseGitLeaseStartup(t *testing.T, c *composition, ownershipError error) {
	t.Helper()
	stop := errors.New("stop after Git ownership")
	builders := constructors{
		CacheNew:  func(context.Context, *composition) (Part, error) { return Part{Name: "Git cache"}, ownershipError },
		NativeNew: func(context.Context, *composition) (Part, error) { return Part{}, stop },
	}
	life := newLifecycle(t.Context(), nil)
	defer life.cancel()
	want := ownershipError
	if want == nil {
		want = stop
	}
	if err := assembleOwners(t.Context(), c, life, builders); !errors.Is(err, want) {
		t.Fatalf("Git startup boundary: %v", err)
	}
}
