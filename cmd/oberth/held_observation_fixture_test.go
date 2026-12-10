package main

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/testwait"
	"log/slog"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
)

// Keep explicit actions on the same executor while each simulated native change
// gets a completed observer pass before the public read assertions.
type heldStatusNative struct {
	holdNative
	fixture *heldStatusFixture
}

func (n heldStatusNative) LiveHolds(ctx context.Context, r stateport.Run) ([]model.LiveHold, error) {
	if n.fixture.observed != nil {
		return n.fixture.observed.LiveHolds(ctx, r)
	}
	return n.holdNative.LiveHolds(ctx, r)
}

func (f *heldStatusFixture) observe(t *testing.T) {
	t.Helper()
	ctx, cancel := testwait.Context(t)
	defer cancel()
	started := time.Now() //nolint:forbidigo // This is the observer fixture watchdog, not the native hold TTL.
	c := f.config
	c.Runs = heldObservationRuns{heldObservationRunStore: c.Runs, id: f.run.ID}
	c.Reporter = heldStatusReporter{stop: cancel}
	logger := c.Logger
	if logger == nil {
		logger = slog.Default()
	}
	c.Logger = slog.New(heldObservationHandler{Handler: logger.Handler(), stop: cancel})
	e := argojob.New(c)
	if err := e.Run(ctx); !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("observe native hold fixture", err)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("native hold observer not ready after %s: %v; fixture errors: %s", time.Since(started), ctx.Err(), f.errors.String()) //nolint:forbidigo // Diagnose incomplete observation instead of publishing it.
	}
	f.observed = e
}

// Negative fixtures have no successful hold receipt. A native observation error
// is their acknowledgement; waiting for a wall-clock timeout loses that ordering.
type heldObservationHandler struct {
	slog.Handler
	stop context.CancelFunc
}

func (h heldObservationHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= slog.LevelError || h.Handler.Enabled(ctx, level)
}

func (h heldObservationHandler) Handle(ctx context.Context, record slog.Record) error {
	var err error
	if h.Handler.Enabled(ctx, record.Level) {
		err = h.Handler.Handle(ctx, record)
	}
	if record.Message == "native observation failed" {
		h.stop()
	}
	return err
}

func (h heldObservationHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return heldObservationHandler{Handler: h.Handler.WithAttrs(attrs), stop: h.stop}
}

func (h heldObservationHandler) WithGroup(name string) slog.Handler {
	return heldObservationHandler{Handler: h.Handler.WithGroup(name), stop: h.stop}
}

type heldStatusReporter struct{ stop context.CancelFunc }

func (r heldStatusReporter) Finished(context.Context, string, argojob.Observation) error {
	r.stop()
	return nil
}
func (heldStatusReporter) Held(context.Context, model.HeldNotice) error { return nil }
func (r heldStatusReporter) HoldResult(context.Context, model.LiveHold) error {
	r.stop()
	return nil
}

type heldObservationRunStore = argojob.Runs
type heldObservationRuns struct {
	heldObservationRunStore
	id string
}

func (r heldObservationRuns) Runs(ctx context.Context, q stateport.RunFilter) ([]stateport.Run, error) {
	run, err := r.Run(ctx, r.id)
	if err != nil {
		return nil, err
	}
	if q.Cursor != "" || run.Status != q.Status {
		return []stateport.Run{}, nil
	}
	return []stateport.Run{run}, nil
}

func TestObservedCLIHoldViewsAndAgentPickup(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	pods := f.config.Pods.(*argofake.Pods)
	execs, gets := 0, 0
	pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		execs++
		return errors.New("read attempted a pod exec")
	}
	pods.GetFunc = func() (*core.Pod, error) {
		gets++
		return nil, errors.New("read attempted a pod get")
	}
	for _, tc := range []struct {
		words []string
		gets  int
	}{
		{[]string{"run", "get", f.run.ID, "--json"}, 0},
		{[]string{"run", "list", "--held", "--json"}, 0},
		{[]string{"run", "hold", "list", f.run.ID, "--json"}, 1},
		{[]string{"run", "wait", f.run.ID, "--until", "held", "--json"}, 0},
	} {
		before := gets
		app, out, diagnostic := fixture(t, f.svc.Bindings())
		if code := app.run(t.Context(), tc.words); code != 0 {
			t.Fatal("observed hold read failed", tc.words, code, out.String(), diagnostic.String())
		}
		if execs != 0 || gets-before != tc.gets {
			t.Fatal("unexpected Pod access for CLI read", tc.words, execs, gets-before)
		}
	}
}
