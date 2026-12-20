package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type holdListReleasePods struct {
	*siblingStatusPods
	mu       sync.Mutex
	released string
}

func (p *holdListReleasePods) Get(ctx context.Context, name string, opts meta.GetOptions) (*core.Pod, error) {
	if name == p.other.Name {
		return p.other.DeepCopy(), ctx.Err()
	}
	return p.Pods.Get(ctx, name, opts)
}

func (p *holdListReleasePods) Exec(ctx context.Context, q argojob.ExecRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if q.Pod == p.released {
		return io.ErrUnexpectedEOF
	}
	if q.Command[1] == "release" {
		p.released = q.Pod
		generation, id := publicReleaseIdentity(q.Command)
		_, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"closed","generation":%s,"operation_id":%q}`, generation, id)
		return err
	}
	// Both admitted siblings start in the same live helper state.
	q.Pod = p.Object.Name
	return p.siblingStatusPods.Exec(ctx, q)
}

func TestPublicTwoHoldsOneReleased(t *testing.T) {
	t.Parallel()
	seed, siblings, _ := newSiblingStatusFixture(t)
	pods := &holdListReleasePods{siblingStatusPods: siblings}
	pods.other.Status.ContainerStatuses[0].Ready = true
	config := seed.config
	config.Pods = pods
	f := heldStatusFor(t, seed.owner, config, seed.run.ID)
	observeSecondSibling(t, f, pods)
	server := liveLogAPI(t, f.svc.Bindings())
	var initial apicontract.HoldPage
	if err := json.Unmarshal(heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID}), &initial); err != nil || len(initial.Holds) != 2 {
		t.Fatal("fixture must start with two holds", initial, err)
	}
	released, live := initial.Holds[0], initial.Holds[1]
	if !released.Actionable || !live.Actionable {
		t.Fatal(initial)
	}
	inspectReleasedSibling(t, f, released)
	cursor := releasedSiblingEventCursor(t, server, f.run.ID)
	release := []string{"run", "hold", "release", "--id", f.run.ID, "--step", released.Step, "--category", "other", "--reason", "source change"}
	if _, diagnostic, code := runAgreementCLI(t, f, release); code != 0 {
		t.Fatal(code, diagnostic)
	}
	// Check both the cached held receipt and a new observer with an unreachable released helper.
	for _, stage := range []string{"cached", "unreachable"} {
		t.Run(stage, func(t *testing.T) {
			if stage == "unreachable" {
				observeReleaseSiblings(t, f)
			}
			checkReleasedSiblingReads(t, f, live, cursor)
			checkImplicitSiblingExec(t, f)
		})
	}
	for _, h := range []model.LiveHold{released, live} {
		_, diagnostic, code := runAgreementCLI(t, f, []string{"run", "hold", "exec", "--id", f.run.ID, "--step", h.Step, "--argv", `["true"]`})
		if (code == 0) != (h.PodUID == live.PodUID) {
			t.Error("exec disagrees with list", h, code, diagnostic)
		}
	}
}

func observeSecondSibling(t *testing.T, f *heldStatusFixture, pods *holdListReleasePods) {
	t.Helper()
	steps, err := f.owner.c.store.Steps(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	steps = append(steps, stepmodel.RunStep{Path: f.run.Admission.Plan.Entries[1].Path, Name: "other", Status: stepmodel.StepRunning, AttemptCount: 1,
		Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: f.run.Origin.NativeUID()},
		Attempts:   []stepmodel.StepAttempt{{NodeID: "other", PodName: pods.other.Name, Status: stepmodel.StepRunning}}})
	if err := f.owner.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: steps}); err != nil {
		t.Fatal(err)
	}
	observeReleaseSiblings(t, f)
}

// Establish frozen assistance evidence independently of passive listing.
func inspectReleasedSibling(t *testing.T, f *heldStatusFixture, released model.LiveHold) {
	t.Helper()
	_, diagnostic, code := runAgreementCLI(t, f, []string{"run", "hold", "exec", "--id", f.run.ID, "--step", released.Step, "--argv", `["true"]`})
	if code != 0 {
		t.Fatal("could not inspect released sibling", code, diagnostic)
	}
	history, err := f.owner.c.store.AssistHistory(t.Context(), f.run.ID, 0, 50)
	if err != nil || len(history.Cycles) != 1 || history.Count != 1 || history.Cycles[0].Step != released.Step || history.Cycles[0].Actor != f.caller().Actor.Identity {
		t.Fatal("missing attributed released-sibling setup", history, err)
	}
}

type holdListReleaseReporter struct{ heldStatusReporter }

func (r holdListReleaseReporter) HoldResult(_ context.Context, h model.LiveHold) error {
	if h.Step == "other" {
		r.stop()
	}
	return nil
}

func observeReleaseSiblings(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	ctx, cancel := testwait.Context(t)
	defer cancel()
	c := f.config
	c.Runs = heldObservationRuns{heldObservationRunStore: c.Runs, id: f.run.ID}
	c.Reporter = holdListReleaseReporter{heldStatusReporter{stop: cancel}}
	e := newTestExecutor(t, c)
	if err := e.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("observe both held steps", err)
	}
	f.observed = e
}

func checkReleasedSiblingReads(t *testing.T, f *heldStatusFixture, live model.LiveHold, cursor int64) {
	t.Helper()
	server := liveLogAPI(t, f.svc.Bindings())
	checkReleasedSiblingList(t, heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID}), live)
	checkReleasedSiblingView(t, heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID}), live)
	for _, words := range [][]string{{"run", "hold", "list", f.run.ID, "--json"}, {"run", "get", f.run.ID, "--json"}} {
		out, diagnostic, code := runAgreementCLI(t, f, words)
		if code != 0 {
			t.Fatal(code, diagnostic)
		}
		if words[1] == "hold" {
			checkReleasedSiblingList(t, []byte(out), live)
		} else {
			checkReleasedSiblingView(t, []byte(out), live)
		}
	}
	request := httptest.NewRequest("GET", "/api/runs/"+f.run.ID+"?view=dashboard", nil)
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if reply.Code != 200 {
		t.Fatal(reply.Code, reply.Body.String())
	}
	checkReleasedSiblingView(t, reply.Body.Bytes(), live)
	out, diagnostic, code := runAgreementCLI(t, f, []string{"run", "hold", "list", f.run.ID})
	if code != 0 || !strings.Contains(out, "hold ends[0] / outcome: released") {
		t.Error("CLI hold list lost the release outcome", code, out, diagnostic)
	}
	checkReleasedSiblingRunLists(t, f, live, cursor)
}

func checkReleasedSiblingList(t *testing.T, raw []byte, live model.LiveHold) {
	t.Helper()
	var page apicontract.HoldPage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Holds) != 1 || page.Holds[0].PodUID != live.PodUID || !page.Holds[0].Actionable || page.Holds[0].AvailabilityUnknown {
		t.Error("released step remains in hold list", string(raw), err)
	}
	if len(page.HoldEnds) != 1 || page.HoldEnds[0].Outcome != "released" || page.HoldEnds[0].Step != "build" {
		t.Error("hold list lost the release outcome", page.HoldEnds)
	}
	for _, h := range page.Holds {
		checkHoldListReason(t, h.Reason)
	}
}

func checkReleasedSiblingView(t *testing.T, raw []byte, live model.LiveHold) {
	t.Helper()
	var run struct {
		apicontract.RunRecord
		Holds []model.LiveHold `json:"holds"`
	}
	if err := json.Unmarshal(raw, &run); err != nil || run.DisplayReason != "held for a fix" || run.AssistanceExclusion.Step != "build" || run.AssistanceExclusion.Reason != model.AssistanceHeld || len(run.Holds) != 1 || run.Holds[0].Step != live.Step || run.AssistanceHeader != (model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: live.Step}) {
		t.Error("header does not name the live hold", string(raw), err)
	}
	shown, ok := Display("run_get", raw)
	if !ok || !strings.Contains(shown, "held · "+live.Step) {
		t.Error("visible header did not name live hold", shown)
	}
	checkHoldListReason(t, run.DisplayReason)
	checkReleasedSiblingSteps(t, run.Steps)
}

func checkReleasedSiblingSteps(t *testing.T, steps []stepmodel.RunStep) {
	t.Helper()
	for _, step := range steps {
		if step.Path == "build" && step.AssistState != "released" {
			t.Error("run view lost the release outcome", step)
		}
		checkHoldListReason(t, step.DisplayReason)
	}
}

func checkHoldListReason(t *testing.T, reason string) {
	t.Helper()
	if len(reason) > 40 || strings.ContainsAny(reason, "\r\n") {
		t.Error("invalid reason", reason)
	}
}

func checkImplicitSiblingExec(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	_, diagnostic, code := runAgreementCLI(t, f, []string{"run", "hold", "exec", "--id", f.run.ID, "--argv", `["true"]`})
	if code != 0 {
		t.Error("implicit exec did not select live sibling", code, diagnostic)
	}
}
