//go:build linux

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Exercise the real push defaulting, SQLite projections, native binding verifier,
// helper status protocol, service, MCP transport and CLI renderers together.
func TestComposedHeldStatusDefaultAndExplicitPush(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(map[bool]string{false: "default-no-assist-option", true: "explicit-assist=1"}[explicit], func(t *testing.T) {
			f := composeFixture(t, composeBinary(t))
			f.freshDataDirectory(t)
			f.prepareSourceFreeHoldCommit(t)
			setHelperImage(t, f, "oberth.ci/oberth@sha256:"+strings.Repeat("b", 64))
			build := f.deps.constructors.NativeNew
			f.deps.constructors.NativeNew = func(ctx context.Context, c *composition) (Part, error) {
				part, err := build(ctx, c)
				return composedHoldObserverPart(part), err
			}
			cancel, done := f.run(t)
			defer cancel()
			f.checkStarting(t, done)
			f.waitStarted(t, done)
			f.bindClient(t)
			options := []string{"-o", "oberth.run=1"}
			if explicit {
				options = append(options, "-o", "oberth.assist=1")
			}
			if output, err := f.pushResult(t, "refs/heads/held-status", options...); err != nil {
				t.Fatal("assist push refused", output, err)
			}
			run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
			requireArmedAssistOffer(t, run)
			if run.Origin.AssistDefault == explicit {
				t.Fatal("push lost its assist offer origin", run.Origin)
			}
			w := f.nativeWorkflow(t, run)
			config := argojob.Config{Runs: f.owners.c.store, Progress: f.owners.c.store, Workflows: &patchWorkflows{Workflows: argofake.Workflows{Object: w}}, Now: f.clock.Now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
			configurePatchChannels(t, &config, w, f.clock.Now)
			owner := &serverOwners{c: f.owners.c, cache: f.owners.cache, wiring: f.owners.wiring, cluster: f.owners.cluster, settings: f.owners.settings}
			status := heldStatusFor(t, owner, config, run.ID)
			status.checkHeld(t)
		})
	}
}

func composedHoldObserverPart(part Part) Part {
	// This test installs its own native observer with synthetic held pods. The
	// server's empty-workflow observer must not overwrite those step snapshots.
	run := part.Run
	part.Run = func(ctx context.Context) error {
		<-ctx.Done()
		// A canceled Run joins the executor's queue workers without publishing.
		return run(ctx)
	}
	return part
}

func TestComposedHoldProgressHasOneObserver(t *testing.T) {
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	joined := false
	// An in-flight observation of the original empty workflow can overwrite the
	// running attempt installed by the selected synthetic hold observer.
	part := composedHoldObserverPart(Part{Run: func(ctx context.Context) error {
		if err := ctx.Err(); err != nil {
			joined = true
			return err
		}
		return f.owner.c.store.SaveProgress(ctx, f.run.ID, stateport.Progress{Steps: []stepmodel.RunStep{{
			Path: f.run.Admission.Plan.Entries[0].Path, Name: "build", Status: stepmodel.StepPending,
			Diagnostic: &stepmodel.NativeDiagnostic{Source: "workflow"},
		}}})
	}})
	var err error
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- part.Run(ctx) }()
		synctest.Wait()
		cancel()
		err = <-done
	})
	holds, lookupErr := f.observed.LiveHolds(t.Context(), f.run)
	if lookupErr != nil || len(holds) != 1 || !holds[0].Actionable || holds[0].RemainingMS <= 0 {
		t.Fatal("selected observer lost its live hold", holds, lookupErr)
	}
	t.Logf("selected observer: remaining_ms=%d actionable=%v", holds[0].RemainingMS, holds[0].Actionable)
	assertHeldGet(t, heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_get", apicontract.RunGetArgs{ID: f.run.ID}))
	if !errors.Is(err, context.Canceled) || !joined {
		t.Fatal("fixture observer did not retain its shutdown context", err)
	}
}
