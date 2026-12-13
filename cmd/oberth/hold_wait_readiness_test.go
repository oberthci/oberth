package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestPublicWaitWakesWhenObservedHoldBecomesUsable(t *testing.T) {
	for _, transport := range []string{"CLI", "MCP"} {
		for _, until := range []string{"held", "any"} {
			t.Run(transport+"/"+until, func(t *testing.T) { checkPublicHoldWait(t, transport, until) })
		}
	}
}

func checkPublicHoldWait(t *testing.T, transport, until string) {
	t.Helper()
	f := newHeldStatusFixture(t)
	w := f.config.Workflows.(*patchWorkflows).Object
	w.Status.Nodes["gone"] = wf.NodeStatus{ID: "gone", Name: w.Name + ".gone", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded}
	f.observe(t)
	blocked := f.observed
	rows, err := blocked.LiveHolds(t.Context(), f.run)
	if err != nil || len(rows) != 1 || rows[0].Actionable || rows[0].Reason != "run is still finishing" {
		t.Fatal("fixture did not observe unusable hold", rows, err)
	}
	delete(w.Status.Nodes, "gone")
	f.observe(t)
	ready := f.observed
	synctest.Test(t, func(t *testing.T) {
		f := heldStatusFor(t, f.owner, f.config, f.run.ID)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := f.owner.native.Run(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		f.observed = blocked
		done := make(chan string, 1)
		go func() { done <- publicHoldWait(t, f, transport, until) }()
		synctest.Wait()
		time.Sleep(2500 * time.Millisecond) //nolint:forbidigo // synctest owns this clock.
		synctest.Wait()
		select {
		case out := <-done:
			t.Fatal("unusable hold ended wait", out)
		default:
		}
		// Both snapshots came from the native observer. Switching only its
		// published view leaves SQLite and its wake hints untouched.
		f.observed = ready
		time.Sleep(time.Second) //nolint:forbidigo // synctest owns this clock.
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Error("public wait missed newly usable hold")
			if err := f.svc.Shutdown(t.Context()); err != nil {
				t.Error(err)
			}
			<-done
		}
	})
}

func publicHoldWait(t *testing.T, f *heldStatusFixture, transport, until string) string {
	t.Helper()
	if transport == "MCP" {
		raw := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_wait", apicontract.RunWaitArgs{ID: f.run.ID, Until: until, TimeoutS: 30})
		var result apicontract.WaitResult
		if err := json.Unmarshal(raw, &result); err != nil || result.TimedOut || result.Run == nil || result.Run.Next == "" {
			t.Error("MCP wait lost ready hold or next command", string(raw), err)
		}
		return string(raw)
	}
	out, diagnostic, code := runAgreementCLI(t, f, []string{"run", "wait", f.run.ID, "--until", until, "--timeout-s", "30"})
	if code != 0 || !strings.Contains(out, "next:") || strings.Contains(out, "Wait timed out") {
		t.Error("CLI wait lost ready hold or next command", code, out, diagnostic)
	}
	return out
}
