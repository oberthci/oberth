package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func startLogRetentionMaintenance(t *testing.T, c *composition) {
	t.Helper()
	clock := fake.NewClock()
	c.clock = serverClock{clock.Now, clock.Ticker}
	c.health = &health{clock: c.clock, readySignal: make(chan struct{}), success: clock.Now(), validLeaf: func() bool { return true }}
	c.cacheGC = func(context.Context) error {
		t.Error("Git maintenance ran without a tick")
		return nil
	}
	c.cacheNotices = make(chan cacheNotice, 1)
	c.diagnostic = maintenanceLog{make(chan string, 8)}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.maintainCache(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(30 * time.Second):
			t.Error("log maintenance did not stop")
		}
		if clock.ActiveTickers() != 0 {
			t.Error("maintenance ticker leaked")
		}
	})
	if interval := <-clock.Started; interval != time.Hour {
		t.Fatal(interval)
	}
}

func logMaintenanceBarrier(t *testing.T, c *composition) {
	t.Helper()
	c.cacheNotices <- cacheNotice{reason: "barrier"}
	select {
	case <-c.diagnostic.(maintenanceLog).lines:
	case <-time.After(30 * time.Second):
		t.Fatal("maintenance did not return to its loop")
	}
}

func waitLogRetentionPass(t *testing.T, called <-chan struct{}) {
	t.Helper()
	select {
	case <-called:
	case <-time.After(30 * time.Second):
		t.Fatal("log retention did not run without a tick")
	}
}

func assertLogTrimmed(t *testing.T, f deliveryFixture, want bool) {
	t.Helper()
	usage, err := f.o.c.logs.Usage(t.Context(), f.run.ID, f.o.c.clock.Now())
	archiveTestOK(t, err)
	if usage.Trimmed != want || (usage.Body.Logical == 0) != want || usage.Index.Logical == 0 {
		t.Fatal("unexpected retained archive", usage)
	}
}

func TestLogRetentionAfterReadinessDoesNotDelayStartup(t *testing.T) {
	f, _ := archiveTransferFixture(t)
	c := f.o.c
	// This archive predates startup; only readiness may trigger this pass.
	<-c.logs.RetentionNeeded()
	called, release := make(chan struct{}, 1), make(chan struct{})
	defer close(release)
	c.logs.BindRetention(1, func(ctx context.Context) ([]string, error) {
		called <- struct{}{}
		select {
		case <-release:
			return c.store.LogRetentionCandidates(ctx)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	startLogRetentionMaintenance(t, c)
	logMaintenanceBarrier(t, c)
	assertLogTrimmed(t, f, false)
	started := make(chan struct{})
	go func() { c.health.setStarted(true); close(started) }()
	waitLogRetentionPass(t, called)
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("retention delayed startup")
	}
	archiveTestOK(t, c.health.ready(t.Context()))
	assertLogTrimmed(t, f, false)
	release <- struct{}{}
	logMaintenanceBarrier(t, c)
	assertLogTrimmed(t, f, true)
}

func TestLogRetentionAfterArchiveCompletionWithoutTick(t *testing.T) {
	f := newDeliveryFixture(t)
	c := f.o.c
	c.logs.BindArchiveOwner(c.store)
	archiveTestOK(t, c.logs.Append(t.Context(), f.run.ID, []byte("finished output")))
	called := make(chan struct{}, 2)
	c.logs.BindRetention(1, func(ctx context.Context) ([]string, error) {
		called <- struct{}{}
		return c.store.LogRetentionCandidates(ctx)
	})
	startLogRetentionMaintenance(t, c)
	c.health.setStarted(true)
	waitLogRetentionPass(t, called)
	logMaintenanceBarrier(t, c)
	assertLogTrimmed(t, f, false)
	r, err := c.store.Run(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	archiveTestOK(t, c.store.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	archiveTestOK(t, c.logs.CompleteArchive(t.Context(), r.ID, string(f.w.UID), false))
	waitLogRetentionPass(t, called)
	logMaintenanceBarrier(t, c)
	assertLogTrimmed(t, f, true)
}
