package gitcache

import (
	"context"
	"testing"
)

func TestReleaseAdmissionSharesRepositoryReceiveLock(t *testing.T) {
	c := &Cache{config: Config{Root: t.TempDir()}, gates: &repositoryGates{repos: map[string]chan struct{}{}}}
	const repo = "origin/team/widget"
	p, err := c.path(repo)
	if err != nil {
		t.Fatal(err)
	}
	// This is the slot held by Receive, including its durable delivery callback.
	slot := c.repositoryGate(p + "/receive")
	unlock, err := c.LockReceive(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(slot) != 1 {
		unlock()
		t.Fatal("release admission did not acquire the receive slot")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := acquireReceive(ctx, slot, nil); err == nil {
		<-slot
		t.Fatal("receive bypassed a release admission already in progress")
	}
	unlockOther, err := c.LockReceive(t.Context(), "origin/team/other")
	if err != nil {
		t.Fatal("another repository was blocked", err)
	}
	unlockOther()
	unlock()
	if err := acquireReceive(t.Context(), slot, nil); err != nil {
		t.Fatal(err)
	}
	defer func() { <-slot }()
	if unlock, err := c.LockReceive(ctx, repo); err == nil {
		unlock()
		t.Fatal("release admission bypassed a receive already in progress")
	}
}
