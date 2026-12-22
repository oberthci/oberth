package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	kexec "k8s.io/client-go/util/exec"
)

const sourceFreeSiblingWorkflow = `apiVersion: argoproj.io/v1alpha1
kind: Workflow
metadata: {generateName: sibling-}
spec:
  entrypoint: group
  templates:
    - name: group
      dag:
        tasks:
          - {name: build, template: build}
          - {name: other, template: build}
    - name: build
      container:
        image: oberth.ci/test:1
        command: [sh, -c, 'exit 7']
`

type siblingStatusPods struct {
	*argofake.Pods
	other         *core.Pod
	since         time.Time
	execs, reruns int
	generation    int64
}

func (p siblingStatusPods) List(ctx context.Context, _ meta.ListOptions) (*core.PodList, error) {
	return &core.PodList{Items: []core.Pod{*p.Object.DeepCopy(), *p.other.DeepCopy()}}, ctx.Err()
}

func (p *siblingStatusPods) Exec(_ context.Context, q argojob.ExecRequest) error {
	if q.Pod == p.other.Name {
		return kexec.CodeExitError{Code: 122}
	}
	id := ""
	for i, word := range q.Command {
		if word == "--operation-id" {
			id = q.Command[i+1]
		}
	}
	reply := map[string]any{"t": "held", "generation": p.generation, "operation_id": id, "original_exit": 7, "heldSince": p.since, "offered_at": p.since, "ttl": 180, "remaining_ms": 180000}
	switch q.Command[1] {
	case "exec":
		p.execs++
		reply["t"] = "exit"
	case "rerun":
		p.reruns++
		reply["t"] = "rerunning"
	}
	_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
	return json.NewEncoder(q.Err).Encode(reply)
}

func newSiblingStatusFixture(t *testing.T) (*heldStatusFixture, *siblingStatusPods, *wf.Workflow) {
	t.Helper()
	f, pods, w := siblingStatusFixture(t, holdWorkflowFixture{document: sourceFreeSiblingWorkflow, defaultHold: true})
	for _, template := range w.Spec.Templates {
		if len(template.Inputs.Artifacts) != 0 {
			t.Fatal("source-free fixture gained an artifact", template.Name)
		}
	}
	return f, pods, w
}

func siblingStatusFixture(t *testing.T, input holdWorkflowFixture) (*heldStatusFixture, *siblingStatusPods, *wf.Workflow) {
	t.Helper()
	delivery := newDeliveryFixture(t)
	config, w := prepareHoldWorkflow(t, delivery, io.Discard, input)
	configurePatchChannels(t, &config, w, delivery.o.c.clock.Now)
	root := wf.NodeStatus{ID: w.Name, Name: w.Name, TemplateName: "group", Type: wf.NodeTypeDAG, Phase: wf.NodeRunning}
	held := w.Status.Nodes["node"]
	held.Name, held.DisplayName, held.BoundaryID = w.Name+".build", "build", root.ID
	other := held
	other.ID, other.Name, other.DisplayName = "other", w.Name+".other", "other"
	w.Status.Nodes = wf.Nodes{root.ID: root, held.ID: held, other.ID: other}
	pods := config.Pods.(*argofake.Pods)
	pods.Object.Annotations["workflows.argoproj.io/node-name"] = held.Name
	sibling := pods.Object.DeepCopy()
	sibling.Name, sibling.UID = "other-pod", "other-pod-uid"
	sibling.Annotations["workflows.argoproj.io/node-id"], sibling.Annotations["workflows.argoproj.io/node-name"] = other.ID, other.Name
	sibling.Status.ContainerStatuses[0].Ready = false
	config.Pods = &siblingStatusPods{Pods: pods, other: sibling, since: delivery.o.c.clock.Now(), generation: 1}
	config.Cache.(*argofake.Cache).PodObjects = []*core.Pod{pods.Object, sibling}
	f := heldStatusFor(t, delivery.o, config, "abcdef1234567890abcdef1234567890")
	if !f.run.Origin.AssistDefault || f.run.Origin.Actor != "operator" || f.run.Origin.Trigger != "branch" {
		t.Fatal("fixture did not admit a default branch hold by the pusher", f.run.Origin)
	}
	return f, config.Pods.(*siblingStatusPods), w
}

func TestCLIDefaultSourceFreeHoldBesideRunningSibling(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"running", "pending", "terminating"} {
		t.Run(state, func(t *testing.T) { checkCLISiblingResumeWindow(t, state) })
	}
}

func checkCLISiblingResumeWindow(t *testing.T, state string) {
	t.Helper()
	f, pods, w := newSiblingStatusFixture(t)
	f.patchUsesObservation = true
	switch state {
	case "pending":
		other := w.Status.Nodes["other"]
		other.Phase = wf.NodePending
		w.Status.Nodes[other.ID] = other
		pods.other.Status.Phase = core.PodPending
	case "terminating":
		pods.other.DeletionTimestamp = new(meta.NewTime(f.owner.c.clock.Now()))
	}
	f.observe(t)
	pusher := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert"}, CredentialID: "pusher"}
	runCLI := func(caller apicontract.Caller, want int, words ...string) string {
		t.Helper()
		app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
		if code := app.run(t.Context(), words); code != want {
			t.Fatal("CLI returned wrong status", words, code, out.String(), diagnostic.String())
		}
		return out.String() + diagnostic.String()
	}
	h := checkSiblingCLIViews(t, runCLI, pusher, f.run.ID)
	otherPusher := pusher
	otherPusher.Actor.Identity = "other"
	execWords := []string{"run", "hold", "exec", "--id", f.run.ID, "--step", h.Step, "--argv", `["pwd"]`}
	runCLI(otherPusher, 1, execWords...)
	if pods.execs != 0 {
		t.Fatal("another pusher inspected a default hold")
	}
	out := runCLI(pusher, 0, execWords...)
	if pods.execs != 1 || pods.reruns != 0 {
		t.Fatal("pusher could not inspect while the sibling ran", pods.execs, pods.reruns)
	}
	for _, next := range []string{"run patch", "run hold list", "run resume"} {
		line := cliHoldNext(t, out, next)
		words, ok := shellWords(line)
		if !ok {
			t.Fatal("invalid next command", line)
		}
		out = runCLI(pusher, 0, words[1:]...)
	}
	checkSiblingResume(t, f, pods)
	completeSiblingStatus(t, f, pods, w)
	pods.other.DeletionTimestamp = nil
	f.observe(t)
	checkEndedSiblingCLI(t, runCLI, pusher, f.run.ID)
	// A rerun that fails opens a new hold generation; its earlier generation stays ended.
	pods.generation++
	f.observe(t)
	ready := checkReadySiblingCLI(t, runCLI, pusher, f.run.ID)
	if ready.PodUID != h.PodUID || ready.Generation != h.Generation+1 || ready.Step != h.Step {
		t.Fatal("DAG sibling completion changed held identity", h, ready)
	}
	checkSiblingResume(t, f, pods)
}

type holdCLI func(apicontract.Caller, int, ...string) string

func checkSiblingCLIViews(t *testing.T, runCLI holdCLI, pusher apicontract.Caller, id string) model.LiveHold {
	t.Helper()
	raw := runCLI(pusher, 0, "run", "hold", "list", id, "--json")
	var page apicontract.HoldPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Holds) != 1 || !page.Holds[0].Actionable || page.Holds[0].Reason != "held; not opened yet, 3 min left" || page.Holds[0].Detail != "" || page.Holds[0].Remedy != "" {
		t.Fatal("CLI did not offer immediate live resume", raw, err)
	}
	h := page.Holds[0]
	for _, words := range [][]string{{"run", "hold", "list", id}, {"run", "get", id}} {
		for _, suffix := range [][]string{{"--detail"}, {"--json"}} {
			out := strings.Join(strings.Fields(runCLI(pusher, 0, append(words, suffix...)...)), " ")
			if !strings.Contains(out, h.Step) || strings.Contains(out, "resume after") {
				t.Fatal("CLI lost the live hold or retained a sibling wait", out)
			}
		}
	}
	return h
}

func completeSiblingStatus(t *testing.T, f *heldStatusFixture, pods *siblingStatusPods, w *wf.Workflow) {
	t.Helper()
	other := w.Status.Nodes["other"]
	other.Phase = wf.NodeSucceeded
	w.Status.Nodes[other.ID] = other
	pods.other.Status.Phase = core.PodSucceeded
	db := f.owner.c.store
	sequence, err := db.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: f.run.ID, Nodes: 1})
	if err != nil {
		t.Fatal(err)
	}
	err = db.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: f.run.ID, Sequence: sequence, Nodes: []stateport.Node{{NodeID: other.ID, PodUID: string(pods.other.UID), Path: "other", Attempt: 1, Status: stepmodel.StepPassed}}})
	if err != nil {
		t.Fatal(err)
	}
}

func checkSiblingResume(t *testing.T, f *heldStatusFixture, pods *siblingStatusPods) {
	t.Helper()
	current, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil || pods.reruns != 1 || pods.Deletes != 0 || !current.Origin.HasAssistance() || !current.Origin.Assisted || current.Assistance.Count != 1 {
		t.Fatal("sibling completion lost in-place resume or evidence exclusion", current.Origin, current.Assistance, pods.reruns, err)
	}
}

func checkReadySiblingCLI(t *testing.T, runCLI holdCLI, caller apicontract.Caller, id string) model.LiveHold {
	t.Helper()
	raw := runCLI(caller, 0, "run", "hold", "list", id, "--json")
	var page apicontract.HoldPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Holds) != 1 || !page.Holds[0].Actionable {
		t.Fatal("DAG sibling completion did not reopen resume", raw, err)
	}
	return page.Holds[0]
}

func checkEndedSiblingCLI(t *testing.T, runCLI holdCLI, caller apicontract.Caller, id string) {
	t.Helper()
	raw := runCLI(caller, 0, "run", "hold", "list", id, "--json")
	var page apicontract.HoldPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Holds) != 0 {
		t.Fatal("ended generation reappeared after sibling completion", raw, err)
	}
}
