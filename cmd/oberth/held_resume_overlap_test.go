package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type reviewOverlapPods struct {
	*siblingStatusPods
	running       map[string]bool
	hook          func(context.Context, argojob.ExecRequest, func() error) error
	overlapped    bool
	overlapCode   int
	overlapOutput string
}

func (p *reviewOverlapPods) Get(ctx context.Context, name string, o meta.GetOptions) (*core.Pod, error) {
	if name == p.other.Name {
		return p.other.DeepCopy(), ctx.Err()
	}
	return p.Pods.Get(ctx, name, o)
}
func (p *reviewOverlapPods) Exec(ctx context.Context, q argojob.ExecRequest) error {
	reply := func() error {
		id := ""
		for i, s := range q.Command {
			if s == "--operation-id" {
				id = q.Command[i+1]
			}
		}
		state := "held"
		if p.running[q.Pod] {
			state = "rerunning"
		}
		if q.Command[1] == "rerun" {
			p.reruns++
			p.running[q.Pod] = true
			state = "rerunning"
		}
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(map[string]any{"t": state, "generation": 1, "operation_id": id, "original_exit": 7, "heldSince": p.since, "offered_at": p.since, "ttl": 180, "remaining_ms": 180000})
	}
	if p.hook != nil {
		return p.hook(ctx, q, reply)
	}
	return reply()
}
func TestReviewRound3CLIOverlappingResumes(t *testing.T) {
	t.Parallel()
	for _, afterReply := range []bool{false, true} {
		name := "before-reply-control"
		if afterReply {
			name = "after-reply-overlap"
		}
		t.Run(name, func(t *testing.T) { checkCLIOverlappingResumes(t, afterReply) })
	}
}
func checkCLIOverlappingResumes(t *testing.T, afterReply bool) {
	t.Helper()
	original, pods, w := newSiblingStatusFixture(t)
	pods.other.Status.ContainerStatuses[0].Ready = true
	transport := &reviewOverlapPods{siblingStatusPods: pods, running: map[string]bool{}}
	config := original.config
	config.Pods = transport
	f := heldStatusFor(t, original.owner, config, original.run.ID)
	transport.hook = transport.overlap(t, f, afterReply)
	// Holds are read from the observer's last result (#2010), so observe before resuming.
	f.observe(t)
	runCLI := f.overlapCLI(t)
	code, out := runCLI(t.Context(), "build", string(pods.Object.UID))
	transport.checkRefused(t)
	current, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil || !transport.overlapped || current.Assistance.Count != 1 || !current.Origin.HasAssistance() {
		t.Fatal("composed fixture did not count exactly one accepted resume with overlap excluded", err, transport.overlapped, current.Assistance, current.Origin)
	}
	t.Logf("CLI exit=%d accepted cycles=%d reruns=%d output=%s", code, current.Assistance.Count, pods.reruns, out)
	if code != 0 || pods.reruns != 1 || transport.running[pods.other.Name] {
		t.Fatal("CLI dispatched while sibling was running", code, current.Assistance.Count, pods.reruns, out)
	}
	completeOverlappingBuild(t, f, transport, w)
	code, out = runCLI(t.Context(), "other", string(pods.other.UID))
	if code != 0 || pods.reruns != 2 || !transport.running[pods.other.Name] {
		t.Fatal("later explicit CLI retry remained blocked", code, pods.reruns, out)
	}
}
func (f *heldStatusFixture) overlapCLI(t *testing.T) func(context.Context, string, string) (int, string) {
	t.Helper()
	pusher := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert"}, CredentialID: "pusher"}
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), pusher)
	return func(ctx context.Context, step, uid string) (int, string) {
		out.Reset()
		diagnostic.Reset()
		code := app.run(ctx, []string{"run", "resume", f.run.ID, "--step", step, "--pod-uid", uid, "--hold-generation", "1"})
		return code, out.String() + diagnostic.String()
	}
}
func (p *reviewOverlapPods) overlap(t *testing.T, f *heldStatusFixture, afterReply bool) func(context.Context, argojob.ExecRequest, func() error) error {
	runCLI := f.overlapCLI(t)
	return func(ctx context.Context, q argojob.ExecRequest, reply func() error) error {
		if p.overlapped || q.Pod != p.other.Name || q.Command[1] != "status" {
			return reply()
		}
		current, err := f.owner.c.store.Run(ctx, f.run.ID)
		if err != nil {
			return err
		}
		if len(current.Assistance.Cycles) != 1 {
			return reply()
		}
		if current.Assistance.Count != 0 {
			t.Fatal("reservation counted before final sibling checks", current.Assistance)
		}
		p.overlapped = true
		var replyErr error
		if afterReply {
			replyErr = reply()
		}
		p.overlapCode, p.overlapOutput = runCLI(ctx, "other", string(p.other.UID))
		if afterReply {
			return replyErr
		}
		return reply()
	}
}
func (p *reviewOverlapPods) checkRefused(t *testing.T) {
	t.Helper()
	if p.overlapCode != 1 || !strings.Contains(p.overlapOutput, "run_wait") || !strings.Contains(p.overlapOutput, "until=held") {
		t.Fatalf("overlapping explicit CLI resume did not refuse with wait guidance: code=%d reruns=%d output=%s", p.overlapCode, p.reruns, p.overlapOutput)
	}
}

func completeOverlappingBuild(t *testing.T, f *heldStatusFixture, pods *reviewOverlapPods, w *wf.Workflow) {
	t.Helper()
	n := w.Status.Nodes["node"]
	n.Phase = wf.NodeSucceeded
	w.Status.Nodes[n.ID] = n
	pods.Object.Status.Phase = core.PodSucceeded
	db := f.owner.c.store
	sequence, err := db.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: f.run.ID, Nodes: 1})
	if err != nil {
		t.Fatal(err)
	}
	err = db.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: f.run.ID, Sequence: sequence, Nodes: []stateport.Node{{NodeID: n.ID, PodUID: string(pods.Object.UID), Path: "build", Attempt: 1, Status: stepmodel.StepPassed}}})
	if err != nil {
		t.Fatal(err)
	}
}
