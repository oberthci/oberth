package main

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func TestHeldSnapshotWithQueuedSibling(t *testing.T) {
	for _, first := range []bool{false, true} {
		t.Run(fmt.Sprint(first), func(t *testing.T) {
			f := queuedSnapshotFixture(t, first, false)
			checkQueuedSnapshotWires(t, f)
			checkQueuedSnapshotCLI(t, f, first, false)
		})
	}
}

func TestHeldSnapshotKeepsQueuedRetryHistory(t *testing.T) {
	for _, first := range []bool{false, true} {
		t.Run(fmt.Sprint(first), func(t *testing.T) {
			f := queuedSnapshotFixture(t, first, true)
			checkQueuedSnapshotWires(t, f)
			checkQueuedSnapshotCLI(t, f, first, true)
		})
	}
}

func checkQueuedSnapshotWires(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	server := liveLogAPI(t, f.svc.Bindings())
	raw, refused := heldStatusToolReply(t, server, "run_logs", apicontract.RunLogsArgs{ID: f.run.ID, Tail: new(true)})
	if refused || !strings.Contains(string(raw), "held failure tail") {
		t.Fatal(string(raw), refused)
	}
	req := httptest.NewRequest("GET", "/api/runs/"+f.run.ID+"/logs?tail=true", nil)
	req.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, req)
	if reply.Code != 200 || !strings.Contains(reply.Body.String(), "held failure tail") {
		t.Fatal(reply.Code, reply.Body.String())
	}
}

func checkQueuedSnapshotCLI(t *testing.T, f *heldStatusFixture, first, history bool) {
	t.Helper()
	app, out, diagnostic := fixture(t, f.svc.Bindings())
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.Canceled }
	if code := app.run(t.Context(), []string{"log", f.run.ID, "--tail"}); code != 0 || waits != 0 {
		t.Fatal(code, waits, out.String(), diagnostic.String())
	}
	text := out.String()
	if strings.Count(text, "held failure tail\n") != 1 {
		t.Fatal(text)
	}
	checkQueuedSnapshotNotice(t, text, history)
	a, b := "== build ==", "== other =="
	if first {
		a, b = b, a
	}
	if strings.Index(text, a) >= strings.Index(text, b) {
		t.Fatal("snapshot lost plan order", text)
	}
}

func checkQueuedSnapshotNotice(t *testing.T, text string, history bool) {
	t.Helper()
	if history {
		if strings.Count(text, "prior sibling failure\n") != 1 || strings.Contains(text, "step not started") {
			t.Fatal("retry history replaced by an unstarted notice", text)
		}
		return
	}
	if !strings.Contains(text, "== other ==\nstep not started\n") || !strings.Contains(text, "Reason: waiting to start") {
		t.Fatal("missing queued sibling notice/reason", text)
	}
}

func queuedSnapshotFixture(t *testing.T, first, history bool) *heldStatusFixture {
	t.Helper()
	document := sourceFreeSiblingWorkflow
	if first {
		document = strings.Replace(document, "- {name: build, template: build}\n          - {name: other, template: build}", "- {name: other, template: build}\n          - {name: build, template: build}", 1)
	}
	if history {
		document = strings.Replace(document, "- {name: other, template: build}", "- {name: other, template: retrying}", 1)
		document += "    - name: retrying\n      retryStrategy: {limit: 2}\n      container:\n        image: oberth.ci/test:1\n        command: [sh, -c, 'exit 7']\n"
	}
	f, siblings, w := siblingStatusFixture(t, holdWorkflowFixture{document: document, defaultHold: true})
	other := w.Status.Nodes["other"]
	other.Phase = wf.NodePending
	if history {
		addQueuedSiblingRetry(w, &other)
	}
	w.Status.Nodes["other"] = other
	siblings.other.Status.Phase = core.PodPending
	siblings.other.Status.ContainerStatuses = nil
	observation, err := argojob.Project(t.Context(), argojob.Projection{Plan: f.run.Admission.Plan, Workflow: w, Pods: []*core.Pod{siblings.Object, siblings.other}})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.owner.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: observation.Steps}); err != nil {
		t.Fatal(err)
	}
	f.observe(t)
	pods := &reviewSiblingLogPods{siblingStatusPods: siblings}
	pods.Object.Spec.Containers = []core.Container{{Name: "main"}}
	f.config.Pods = pods
	f.owner.native = newTestExecutor(t, f.config)
	entry := runlog.ContainerLog{NodeID: "node", Step: "build", PodUID: string(pods.Object.UID), PodName: pods.Object.Name, Namespace: pods.Object.Namespace, Container: "main", Main: true, State: runlog.Following}
	if err = f.owner.c.logs.Track(t.Context(), f.run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
	if history {
		captureQueuedSiblingHistory(t, f)
	}
	assertReviewHeldSiblingSteps(t, f, stepmodel.StepQueued, first)
	return f
}

func addQueuedSiblingRetry(w *wf.Workflow, other *wf.NodeStatus) {
	other.Type, other.Phase, other.TemplateName = wf.NodeTypeRetry, wf.NodeRunning, "retrying"
	other.Children = []string{"other-one", "other-two"}
	w.Status.Nodes["other-one"] = wf.NodeStatus{ID: "other-one", Name: other.Name + "(0)", TemplateName: "retrying", Type: wf.NodeTypePod, Phase: wf.NodeFailed, BoundaryID: other.BoundaryID}
	w.Status.Nodes["other-two"] = wf.NodeStatus{ID: "other-two", Name: other.Name + "(1)", TemplateName: "retrying", Type: wf.NodeTypePod, Phase: wf.NodePending, BoundaryID: other.BoundaryID}
}

func captureQueuedSiblingHistory(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	entry := runlog.ContainerLog{NodeID: "other-one", Step: "other", PodUID: "prior-sibling-pod", PodName: "prior-sibling", Namespace: f.run.Admission.Identity.Namespace, Container: "main", Main: true}
	reservation, err := f.owner.c.logs.Reserve(t.Context(), f.run.ID, entry)
	if err != nil {
		t.Fatal(err)
	}
	if err = reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("prior sibling failure\n"))}); err != nil {
		t.Fatal(err)
	}
}
