package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestEventsWaitShowsNativeHoldEnds(t *testing.T) {
	for _, outcome := range []string{"released", "resumed, passed", "expired"} {
		for _, explicit := range []bool{false, true} {
			t.Run(fmt.Sprint(outcome, "/explicit=", explicit), func(t *testing.T) { checkNativeHoldEndLine(t, outcome, explicit) })
		}
	}
}

func checkNativeHoldEndLine(t *testing.T, outcome string, explicit bool) {
	t.Helper()
	f := newHeldStatusFixture(t)
	f.observe(t)
	rows, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	h := rows[0]
	useNativeHoldRows(t, f, rows)
	for i, label := range []string{"lane", "helper"} {
		c := f.caller()
		c.Agent = label
		c.Host = "box"
		c.LeaseSession = fmt.Sprint("session-", i)
		call, err := f.svc.PrepareRunHoldClaim(t.Context(), c, apicontract.RunHoldClaimArgs{ID: f.run.ID, Step: "build", HoldGeneration: h.Generation})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = call(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	before, err := f.owner.c.store.Events(t.Context(), stateport.EventFilter{RunIDs: []string{f.run.ID}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	endNativeHold(t, f, h, outcome)
	c := f.caller()
	c.CredentialID = "credential"
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), c)
	kinds, _ := json.Marshal(model.CIFactKinds())
	if explicit {
		kinds = []byte(`["run.hold_ended"]`)
	}
	args := []string{"events", "wait", "--own", "--kinds", string(kinds), "--after-id", fmt.Sprint(before.LatestID)}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	for _, word := range []string{f.run.ID, "build", "lane@box", "helper@box", outcome, "next: run_get"} {
		if !strings.Contains(out.String(), word) {
			t.Fatalf("events wait missing %q: %s (%s)", word, out.String(), diagnostic.String())
		}
	}
	checkEventResumeCursor(t, out.String(), before.LatestID)
}

func checkEventResumeCursor(t *testing.T, output string, after int64) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[1], "next_after_id: ") {
		t.Fatal("expected one hold end and its resume cursor", output)
	}
	var cursor int64
	if _, err := fmt.Sscanf(lines[1], "next_after_id: %d", &cursor); err != nil || cursor <= after {
		t.Fatal("hold end did not advance the resume cursor", output, err)
	}
}

func endNativeHold(t *testing.T, f *heldStatusFixture, h model.LiveHold, outcome string) {
	t.Helper()
	switch outcome {
	case "expired":
		h.State = "expired"
		h.Actionable = false
		if err := f.svc.ObserveHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	case "released":
		call, err := f.svc.PrepareRunHoldRelease(t.Context(), f.caller(), apicontract.RunHoldReleaseArgs{ID: f.run.ID, Step: "build", Category: "other", Reason: "source change"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = call(t.Context()); err != nil {
			t.Fatal(err)
		}
	case "resumed", "resumed, passed":
		call, err := f.svc.PrepareRunResume(t.Context(), f.caller(), apicontract.RunResumeArgs{ID: f.run.ID, Step: "build", PodUID: h.PodUID, HoldGeneration: h.Generation})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = call(t.Context()); err != nil {
			t.Fatal(err)
		}
		if outcome == "resumed, passed" {
			if err := reportNativeHoldPass(t.Context(), f, h); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func reportNativeHoldPass(ctx context.Context, f *heldStatusFixture, h model.LiveHold) error {
	cycle, err := f.owner.c.store.OpenAssistCycle(ctx, h.RunID, h.NodeID)
	if err != nil {
		return err
	}
	if cycle.Sequence == 0 {
		return fmt.Errorf("no open assist cycle for %s", h.Step)
	}
	h.State, h.Actionable = "passed", false
	h.Results = []model.HoldResult{{Generation: h.Generation, OperationID: fmt.Sprintf("cycle-%d", cycle.Sequence), Outcome: "passed"}}
	return f.svc.ObserveHold(ctx, h)
}

// Native confirmations are supplied at the existing port; service actions,
// SQLite facts, owned-event projection, MCP and the CLI all run unchanged.
func useNativeHoldRows(t *testing.T, f *heldStatusFixture, rows []model.LiveHold) {
	t.Helper()
	useNativeHoldPort(t, f, func() []model.LiveHold { return rows }, nil)
}

func useNativeHoldPort(t *testing.T, f *heldStatusFixture, rows func() []model.LiveHold, afterResume func()) {
	t.Helper()
	db := f.owner.c.store
	holds := contracttest.HoldExecFuncs{ListFunc: func(context.Context, stateport.Run) ([]model.LiveHold, error) { return rows(), nil }, PatchFunc: func(context.Context, stateport.Run, apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
		return apicontract.RunPatch{Available: true, Complete: true}, nil
	}, ExecFunc: func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldInspection) (apicontract.ExecResult, error) {
		return apicontract.ExecResult{}, q.BeforeExec(ctx)
	}, AbandonFunc: func(context.Context, stateport.Run, model.LiveHold) error { return nil }, ResumeFunc: func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		if err := q.BeforeDispatch(ctx); err != nil {
			return err
		}
		if afterResume != nil {
			afterResume()
		}
		return nil
	}}
	svc, err := service.New(t.Context(), service.Config{Publications: db, Promotions: db, MovingGit: f.owner.cache, HoldStore: db, Runs: db, Catalog: db, Events: db, Authority: heldStatusAuthority{}, Git: f.owner, Source: serviceSource{f.owner.wiring, "refs/heads/main"}, Starter: f.owner.wiring, Exec: f.owner, Logs: serverLogs{f.owner}, Holds: holds, Now: f.owner.c.clock.Now, NewID: rand.Text, AfterFunc: func(d time.Duration, fn func()) service.Timer { return time.AfterFunc(d, fn) }, OnError: func(err error) { t.Error(err) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	f.svc = svc
}
