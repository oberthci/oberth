package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestTerminalHoldFailurePublicSurfaces(t *testing.T) {
	checkTerminalHoldPublicSurfaces(t, false)
}

func TestLateHoldFailurePublicSurfaces(t *testing.T) {
	checkTerminalHoldPublicSurfaces(t, true)
}

func checkTerminalHoldPublicSurfaces(t *testing.T, lateReceipt bool) {
	t.Helper()
	f := terminalHeldStatusFixture(t, lateReceipt)
	server := liveLogAPI(t, f.svc.Bindings())
	for _, tool := range []struct {
		name string
		args any
	}{
		{"run_get", apicontract.RunGetArgs{ID: f.run.ID}},
		{"run_list", apicontract.RunListArgs{}},
	} {
		checkTerminalHoldWords(t, heldStatusTool(t, server, tool.name, tool.args))
	}
	request := httptest.NewRequest("GET", "/api/runs/"+f.run.ID+"?view=dashboard", nil)
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if reply.Code != 200 {
		t.Fatal(reply.Code, reply.Body.String())
	}
	checkTerminalHoldWords(t, reply.Body.Bytes())
	for _, args := range [][]string{{"run", "get", f.run.ID, "--json"}, {"run", "list", "--json"}} {
		text, diagnostic, code := runAgreementCLI(t, f, args)
		if code != 0 {
			t.Fatal(code, diagnostic)
		}
		checkTerminalHoldWords(t, []byte(text))
	}
	text, diagnostic, code := runAgreementCLI(t, f, []string{"run", "get", f.run.ID})
	if code != 0 || !strings.Contains(text, "exited with code 2") || strings.Contains(text, "held ·") {
		t.Fatal(code, text, diagnostic)
	}
}

func checkTerminalHoldWords(t *testing.T, raw []byte) {
	t.Helper()
	var record apicontract.RunRecord
	var page apicontract.RunPage
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	if record.ID == "" {
		if err := json.Unmarshal(raw, &page); err != nil || len(page.Runs) < 1 {
			t.Fatal(string(raw), err)
		}
		record = page.Runs[0]
	}
	if record.Status != stepmodel.RunFailed || record.DisplayReason != "exited with code 2" || record.Failure == nil || record.Failure.Class != stepmodel.FailureAuthor {
		t.Errorf("original failure lost: %s", raw)
	}
	if record.AssistanceHeader.Reason == model.AssistanceHeld {
		t.Errorf("terminal held header: %s", raw)
	}
	for _, step := range record.Steps {
		checkTerminalHoldStep(t, step)
	}
}

func terminalHeldStatusFixture(t *testing.T, lateReceipt bool) *heldStatusFixture {
	t.Helper()
	f := newHeldStatusFixture(t)
	f.observe(t)
	holds, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal(holds, err)
	}
	h := holds[0]
	if err = f.svc.Held(t.Context(), h.HeldNotice); err != nil {
		t.Fatal(err)
	}
	w := f.config.Workflows.(*patchWorkflows).Object
	p := f.config.Pods.(*argofake.Pods).Object
	n := w.Status.Nodes[h.NodeID]
	n.Phase, n.Message, n.FinishedAt = wf.NodeFailed, "Step exceeded its deadline", meta.NewTime(f.owner.c.clock.Now())
	w.Spec.ActiveDeadlineSeconds = new(int64(60))
	w.Status.StartedAt = meta.NewTime(n.FinishedAt.Add(-time.Minute))
	p.Status.Phase, p.Status.Reason = core.PodFailed, "DeadlineExceeded"
	p.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 2}}
	in := argojob.Projection{Plan: f.run.Admission.Plan, Workflow: w, Pods: []*core.Pod{p}}
	if lateReceipt {
		w.Status.Nodes[n.ID], w.Status.Phase = n, wf.WorkflowRunning
		in = savedHoldDeadline(t, f, in)
	}
	n = terminalHoldOutput(t, w, n, h)
	w.Status.Nodes[n.ID], w.Status.Phase = n, wf.WorkflowFailed
	out, err := argojob.Project(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.owner.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: out.Steps}); err != nil {
		t.Fatal(err)
	}
	if err = f.svc.Finished(t.Context(), service.FinishedRun{RunID: f.run.ID, Status: out.Status, Reason: out.Reason, Detail: out.Detail, Failure: out.Failure, Diagnostic: out.Diagnostic}); err != nil {
		t.Fatal(err)
	}
	return f
}

func savedHoldDeadline(t *testing.T, f *heldStatusFixture, in argojob.Projection) argojob.Projection {
	t.Helper()
	before, err := argojob.Project(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if before.Steps[0].DisplayReason != "step timed out" || before.Steps[0].FailureClass != stepmodel.FailureDeadline {
		t.Fatal("missing provisional deadline diagnosis", before.Steps[0])
	}
	if err = f.owner.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: before.Steps}); err != nil {
		t.Fatal(err)
	}
	saved, err := f.owner.c.store.Steps(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || saved[0].FailureClass != stepmodel.FailureDeadline {
		t.Fatal("provisional deadline was not persisted", saved)
	}
	in.Previous, in.PreviousNodes = saved, before.Nodes
	return in
}

func checkTerminalHoldStep(t *testing.T, step stepmodel.RunStep) {
	t.Helper()
	wantDetail := "command exited with code 2\nhold ended: expired (native deadline)"
	if step.DisplayReason != "exited with code 2" || step.FailureClass != stepmodel.FailureAuthor || !strings.Contains(step.Detail, wantDetail) {
		t.Errorf("hold ending lost: %+v", step)
	}
}

func terminalHoldOutput(t *testing.T, w *wf.Workflow, n wf.NodeStatus, h model.LiveHold) wf.NodeStatus {
	t.Helper()
	n.Outputs = &wf.Outputs{}
	for _, template := range w.Spec.Templates {
		if template.Name != n.TemplateName {
			continue
		}
		for _, declaration := range template.Outputs.Parameters {
			if declaration.ValueFrom != nil && strings.HasSuffix(declaration.ValueFrom.Path, "/result.json") {
				body := fmt.Sprintf(`{"pod_uid":%q,"generation":1,"original_exit":2,"reason":"signal: terminated"}`, h.PodUID)
				n.Outputs.Parameters = append(n.Outputs.Parameters, wf.Parameter{Name: declaration.Name, Value: wf.AnyStringPtr(body)})
			}
		}
	}
	if len(n.Outputs.Parameters) != 1 {
		t.Fatal("missing wrapper output", n)
	}
	return n
}
