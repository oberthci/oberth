package main

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type isolationArchiveOwner struct {
	*purgeDatabase
	block func(context.Context, string) error
}

func (o isolationArchiveOwner) ArchiveState(ctx context.Context, id string) (logcontract.ArchiveState, error) {
	if err := o.block(ctx, id); err != nil {
		return logcontract.ArchiveState{}, err
	}
	return o.Store.ArchiveState(ctx, id)
}

type purgeIsolationCase struct {
	phase            string
	f                purgeComposition
	reservation      *runlog.Reservation
	entry            runlog.ContainerLog
	started, release chan struct{}
	entered, stopped sync.Once
}

func (c *purgeIsolationCase) unblock() { c.stopped.Do(func() { close(c.release) }) }
func (c *purgeIsolationCase) block(ctx context.Context) error {
	c.entered.Do(func() { close(c.started) })
	select {
	case <-c.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (c *purgeIsolationCase) blockWriter(ctx context.Context, point string) {
	c.f.db.purgeFault = func(at string) error {
		if at == point {
			return c.block(ctx)
		}
		return nil
	}
}
func (c *purgeIsolationCase) blockLookup() {
	c.f.logs.BindArchiveOwner(isolationArchiveOwner{c.f.db, func(ctx context.Context, id string) error {
		if id == "run" {
			return c.block(ctx)
		}
		return nil
	}})
}

func TestPurgeWriterIsolation(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"handoff", "begin", "reconciliation", "removal", "removal-record", "finish", "startup", "cache"} {
		t.Run(phase, func(t *testing.T) { checkPurgeWriterIsolation(t, phase) })
	}
}

func newPurgeIsolationCase(t *testing.T, phase string) *purgeIsolationCase {
	t.Helper()
	c := &purgeIsolationCase{phase: phase, f: newPurgeComposition(t, false, false, false), started: make(chan struct{}), release: make(chan struct{})}
	input := purgeReacceptance(t, c.f.input, "other")
	_, err := purgeAccept(t.Context(), c.f.db, input)
	archiveTestOK(t, err)
	archiveTestOK(t, c.f.logs.Append(t.Context(), "other", []byte("live\n")))
	c.entry = runlog.ContainerLog{NodeID: "other-node", Step: "build", PodUID: "other-pod", PodName: "other-pod", Namespace: "runs", Container: "main", Main: true}
	c.reservation, err = c.f.logs.Reserve(t.Context(), "other", c.entry)
	archiveTestOK(t, err)
	return c
}

func (c *purgeIsolationCase) operation(t *testing.T) func(context.Context) error {
	t.Helper()
	f := &c.f
	switch c.phase {
	case "handoff":
		archiveTestOK(t, f.logs.Append(t.Context(), "run", nil))
		c.blockWriter(t.Context(), "handoff.before-acquire")
		return func(ctx context.Context) error { return f.logs.CompleteArchive(ctx, "run", "uid", false) }
	case "begin":
		p, err := f.logs.PrepareArchive(t.Context(), "run")
		archiveTestOK(t, err)
		c.blockWriter(t.Context(), "begin.before-acquire")
		return func(ctx context.Context) error {
			err := f.db.BeginArchivePurge(ctx, stateport.Action{Actor: "operator"}, store.ArchiveTransfer{RunID: "run", Receipt: "receipt", Snapshot: p.Snapshot})
			_, lookup := p.Resolve(ctx)
			return errors.Join(err, lookup)
		}
	case "removal":
		f.transfer(t)
		c.blockLookup()
		return func(ctx context.Context) error { _, err := f.logs.Purge(ctx, "run"); return err }
	case "removal-record", "finish":
		f.transfer(t)
		progress, err := f.logs.Purge(t.Context(), "run")
		archiveTestOK(t, err)
		if c.phase == "removal-record" {
			c.blockWriter(t.Context(), "removal.before-acquire")
			return func(ctx context.Context) error { return f.db.RecordArchiveRemoval(ctx, "run", "receipt", progress) }
		}
		archiveTestOK(t, f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", progress))
		c.blockWriter(t.Context(), "finish.before-acquire")
		return func(ctx context.Context) error {
			return f.db.FinishPurge(ctx, stateport.Action{Actor: "operator"}, "run", "receipt")
		}
	case "reconciliation":
		p, err := f.logs.PrepareArchive(t.Context(), "run")
		archiveTestOK(t, err)
		archiveTestOK(t, f.db.BeginArchivePurge(t.Context(), stateport.Action{Actor: "operator"}, store.ArchiveTransfer{RunID: "run", Receipt: "receipt", Snapshot: p.Snapshot}))
		c.blockLookup()
		return func(ctx context.Context) error { _, err := p.Resolve(ctx); return err }
	default:
		f.transfer(t)
		if c.phase == "startup" {
			c.restart(t)
		}
		c.blockLookup()
		return func(ctx context.Context) error {
			_, _, err := f.logs.Read(ctx, "run", runlog.ReadRequest{})
			return err
		}
	}
}

func (c *purgeIsolationCase) restart(t *testing.T) {
	t.Helper()
	archiveTestOK(t, c.f.logs.Close())
	logs, err := runlog.Open(t.Context(), c.f.directory, 4096)
	archiveTestOK(t, err)
	t.Cleanup(func() { _ = logs.Close() })
	c.f.logs = logs
	logs.BindArchiveOwner(c.f.db)
	archiveTestOK(t, logs.Append(t.Context(), "other", nil))
	// A restarted final collector recovers the unused reservation, then commits
	// a real capture while the other target's SQL lookup remains blocked.
	c.reservation, err = logs.ReserveFinal(t.Context(), "other", c.entry)
	archiveTestOK(t, err)
}

func checkPurgeWriterIsolation(t *testing.T, phase string) {
	t.Helper()
	c := newPurgeIsolationCase(t, phase)
	defer c.unblock()
	operation := c.operation(t)
	tx, err := c.f.db.sql.BeginTx(t.Context(), nil)
	archiveTestOK(t, err)
	defer func() { _ = tx.Rollback() }()
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() { done <- operation(ctx) }()
	select {
	case <-c.started:
	case <-ctx.Done():
		_ = tx.Rollback()
		c.unblock()
		t.Fatal("phase did not reach SQL", ctx.Err())
	}
	// All progress assertions execute before the SQL writer and phase barrier
	// are released. A timeout here cannot be hidden by eventual SQL completion.
	c.checkOtherProgress(t)
	_ = tx.Rollback()
	c.unblock()
	err = <-done
	if phase == "startup" || phase == "cache" {
		if err == nil {
			t.Fatal("startup/cache ignored pending receipt")
		}
	} else {
		archiveTestOK(t, err)
	}
	c.f.db.purgeFault = nil
}

func (c *purgeIsolationCase) checkOtherProgress(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	appendErr := c.f.logs.Append(ctx, "other", []byte("progress\n"))
	captureErr := c.reservation.Capture(ctx, runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("captured\n")), Complete: true})
	_, readErr := c.f.logs.Containers(ctx, "other")
	receiptErr := c.f.logs.RecordInfrastructure(ctx, runlog.InfrastructureReceipt{RunID: "other", WorkflowUID: "uid", NodeID: "node", PodUID: "pod", Kind: "source"})
	for _, err := range []error{appendErr, captureErr, readErr, receiptErr} {
		if err != nil {
			t.Error("unrelated log operation waited for SQL", err)
		}
	}
	if c.phase != "startup" && c.phase != "cache" {
		target, cancelTarget := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancelTarget()
		if err := c.f.logs.Append(target, "run", []byte("late")); err == nil {
			t.Error("sealed target admitted write")
		}
	}
}
