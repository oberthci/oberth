package gitcache

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestReleaseAdmissionSharesRepositoryReceiveLock(t *testing.T) {
	c := releaseGateCache(t)
	const repo = "origin/team/widget"
	p, err := c.path(repo)
	if err != nil {
		t.Fatal(err)
	}
	// This is the slot held by Receive, including its durable delivery callback.
	slot := c.repositoryGate(p + "/receive")
	unlock, err := c.BeginReceive(t.Context(), ReceiveRequest{Repository: repo})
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
	unlockOther, err := c.BeginReceive(t.Context(), ReceiveRequest{Repository: "origin/team/other"})
	if err != nil {
		t.Fatal("another repository was blocked", err)
	}
	unlockOther()
	unlock()
	if err := acquireReceive(t.Context(), slot, nil); err != nil {
		t.Fatal(err)
	}
	defer func() { <-slot }()
	if unlock, err := c.BeginReceive(ctx, ReceiveRequest{Repository: repo}); err == nil {
		unlock()
		t.Fatal("release admission bypassed a receive already in progress")
	}
}

func releaseGateCache(t *testing.T) *Cache {
	t.Helper()
	return &Cache{ctx: t.Context(), config: Config{Root: t.TempDir(), AdmissionTimeout: time.Second}, gates: &repositoryGates{repos: map[string]chan struct{}{}}, activeMu: &sync.Mutex{}}
}

func TestReleaseAdmissionHonorsReceiveRecoveryFence(t *testing.T) {
	for _, kind := range []string{"blocked", "corrupt-record"} {
		t.Run(kind, func(t *testing.T) {
			c, p := unrecoveredReleaseCache(t, kind)
			const repo = "origin/team/widget"
			unlock, err := c.BeginReceive(t.Context(), ReceiveRequest{Repository: repo, Deliver: func(context.Context, ReceiveEvent) (ReceiveFeedback, error) {
				t.Error("unrecoverable receive was delivered")
				return ReceiveFeedback{}, nil
			}})
			if err == nil {
				unlock()
				t.Fatal("release admission bypassed receive recovery")
			}
			if len(c.repositoryGate(p+"/receive")) != 0 || len(c.repositoryGate(p)) != 0 {
				t.Fatal("recovery refusal retained a repository slot")
			}
			var corrupt *CorruptReceiveError
			if kind == "corrupt-record" && !errors.As(err, &corrupt) || kind == "blocked" && !strings.Contains(err.Error(), "previous push needs attention") {
				t.Fatal("wrong recovery refusal", err)
			}
		})
	}
}

func unrecoveredReleaseCache(t *testing.T, kind string) (*Cache, string) {
	t.Helper()
	c := releaseGateCache(t)
	p, err := c.path("origin/team/widget")
	if err != nil {
		t.Fatal(err)
	}
	if kind == "blocked" {
		c.recordReplayProblem(p, io.ErrClosedPipe)
		return c, p
	}
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, receiveRecordFile), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	return c, p
}
