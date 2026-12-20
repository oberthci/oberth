package argojob_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const pauseReceiptDAG = `
apiVersion: argoproj.io/v1alpha1
kind: Workflow
spec:
  entrypoint: main
  templates:
  - name: main
    dag:
      tasks:
      - {name: held, template: fail}
      - {name: done, template: ok}
      - {name: peer, template: ok}
      - {name: later, template: ok, dependencies: [peer]}
  - name: fail
    container:
      image: example.test/build:1
      command: [sh, -c]
      args: ['exit 7']
  - name: ok
    container:
      image: example.test/build:1
      command: [sh, -c]
      args: ['exit 0']
      readinessProbe: {exec: {command: ["true"]}}
`

func TestHoldPausePreventsNativeStartWhileReceiptPending(t *testing.T) {
	for _, tc := range []string{"durable", "delayed", "no listener"} {
		t.Run(tc, func(t *testing.T) {
			checkHoldObservationWithReceipt(t, tc)
		})
	}
}

func pauseReceiptPods(w *wf.Workflow) map[string]*core.Pod {
	w.Status.Phase = wf.WorkflowRunning
	root := nativeNode(w.Name, "", wf.NodeRunning, 1)
	root.Name, root.TemplateName, root.Type = w.Name, "main", wf.NodeTypeDAG
	root.FinishedAt = meta.Time{}
	w.Status.Nodes = wf.Nodes{}
	pods := map[string]*core.Pod{}
	for _, name := range []string{"held", "done", "peer"} {
		n := nativeNode(w.NodeID(w.Name+"."+name), "."+name, wf.NodeRunning, 1)
		n.Name, n.TemplateName, n.DisplayName, n.BoundaryID = w.Name+"."+name, "ok", name, w.Name
		if name == "held" {
			n.TemplateName = "fail"
		}
		pod := nativePod(w, n, 0)
		if name == "done" {
			pod.Status.Phase = core.PodSucceeded
			n.Phase = wf.NodeSucceeded
			n.TaskResultSynced = new(true)
		} else {
			n.FinishedAt = meta.Time{}
			pod.Status.Phase = core.PodRunning
			pod.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
			pod.Status.ContainerStatuses[0].Ready = true
		}
		w.Status.Nodes[n.ID] = n
		root.Children = append(root.Children, n.ID)
		pods[name] = pod
	}
	w.Status.Nodes[w.Name] = root
	return pods
}

func checkNativeStartDuringHoldPause(t *testing.T, w *wf.Workflow, wantStart bool) {
	t.Helper()
	dir := t.TempDir()
	raw, err := json.Marshal(w)
	compositionOK(t, err)
	file := filepath.Join(dir, "input.json")
	compositionOK(t, os.WriteFile(file, raw, 0600))
	cmd := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthHoldPauseWhileReceiptPending$", "-test.v")
	cmd.Env = controllertest.Environment("OBERTH_HOLD_PAUSE_INPUT=" + file)
	out, err := controllertest.Output(cmd)
	if err != nil {
		t.Fatalf("controller: %v\n%s", err, out)
	}
	data, err := os.ReadFile(file + ".started")
	compositionOK(t, err)
	t.Logf("Argo after peer finished: %s", data)
	if (string(data) == "later started") != wantStart {
		t.Error("wrong start decision while the verified held Pod is waiting")
	}
}

func checkHoldObservationWithReceipt(t *testing.T, tc string) {
	t.Helper()
	p := delta2Admission(t, pauseReceiptDAG)
	owner := memoryAdmission(t, p)
	flows := &fake.Workflows{}
	listener := &pauseListener{listened: tc != "no listener"}
	rep := &reportSpy{}
	config := argojob.Config{Workflows: flows, Runs: owner, Progress: owner, Now: compositionClock, Reporter: rep, HoldListeners: listener}
	b, err := newTestExecutor(t, config).Create(t.Context(), p)
	compositionOK(t, err)
	r, err := owner.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	r.Origin.AssistRequested = true
	r.Status = stepmodel.RunRunning
	owner.SeedRun(r)
	compositionOK(t, owner.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, b))
	w := flows.Object
	pods := pauseReceiptPods(w)
	if tc == "durable" {
		done := w.NodeID(w.Name + ".done")
		owner.SeedNodes(b.RunID, []stateport.Node{{NodeID: done, PodUID: string(pods["done"].UID), Status: stepmodel.StepPassed, Path: "done"}})
	}
	remote := &fake.Pods{Object: pods["held"]}
	config.Pods = heldSiblings{Pods: remote, second: pods["done"], additional: []*core.Pod{pods["peer"]}}
	config.Cache = &fake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pods["held"], pods["done"], pods["peer"]}}
	f := &liveResumeFixture{config: config, pods: remote}
	f.request.Hold.HeldSince = time.Unix(100, 0)
	transport := actionableTransport(f, 1)
	clockStopped := false
	remote.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Pod != pods["held"].Name {
			t.Errorf("unexpected probe %s", q.Pod)
		}
		if q.Command[1] == "pause" {
			clockStopped = true
		}
		return transport(ctx, q)
	}
	var live model.LiveHold
	var opened int
	rep.HeldFunc = func(context.Context, model.HeldNotice) error { opened++; return nil }
	rep.HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.State == "held" {
			live = h
		}
		return nil
	}
	e := newTestExecutor(t, config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), b))
	w = flows.Object
	t.Logf("actionable=%t reason=%q listener=%t asks=%d stop-clock=%t suspend=%t", live.Actionable, live.Reason, listener.listened, listener.asks, clockStopped, w.Spec.Suspend != nil && *w.Spec.Suspend)
	requireReceiptWaitObservation(t, live, tc == "durable", clockStopped)
	if want := map[string]int{"durable": 1}[tc]; opened != want {
		t.Fatalf("journal openings = %d, want %d", opened, want)
	}
	checkNativeStartDuringHoldPause(t, w, !listener.listened)
}

func requireReceiptWaitObservation(t *testing.T, live model.LiveHold, durable, clockStopped bool) {
	t.Helper()
	if live.NodeID == "" || durable != live.Actionable || !durable && (!live.ResumePending() || !clockStopped) {
		t.Fatalf("bad setup: %q %q", live.Reason, live.Detail)
	}
}
