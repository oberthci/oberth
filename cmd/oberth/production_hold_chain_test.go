package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/file"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Replay the retained Colors Steps graph through the public hold loop.
// The artifact variant retains a producer output as a unit input.
// The PVC variant adds the cleanup policy recorded in the kit incident (#1984).
// Helper replies and later generations are simulated; no cluster is required.
func TestProductionHoldChain(t *testing.T) {
	for _, pvc := range []bool{false, true} {
		for _, storage := range []string{"inline", "compressed", "offloaded"} {
			t.Run(fmt.Sprintf("completion-pvc=%t/%s", pvc, storage), func(t *testing.T) {
				checkProductionHoldChain(t, pvc, storage)
			})
		}
	}
}

func checkProductionHoldChain(t *testing.T, pvc bool, storage string) {
	t.Helper()
	f, helper := productionHoldChain(t, pvc, storage)
	var digest string
	for generation := int64(1); generation <= 2; generation++ {
		h := f.listAndWait(t, generation)
		f.checkLiveLog(t)
		f.run(t, 1, "run", "hold", "exec", "--id", f.status.run.ID, "--step", h.Step, "--argv", `["sh","-c","exit 7"]`, "--json")
		f.run(t, 0, "run", "hold", "exec", "--id", f.status.run.ID, "--step", h.Step, "--argv", `["true"]`, "--json")
		if generation == 2 {
			f.run(t, 1, "run", "resume", f.status.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1")
			f.run(t, 1, "run", "patch", f.status.run.ID, "--step", h.Step, "--sha256", digest, "--byte-offset", "64", "--json")
		}
		patch := f.readPatch(t, h.Step)
		if !strings.Contains(patch, "+fix 1") || generation == 2 && !strings.Contains(patch, "+fix 2") {
			t.Fatal("combined patch lost a generation", patch)
		}
		resume := []string{"run", "resume", f.status.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", strconv.FormatInt(generation, 10)}
		f.run(t, 0, resume...)
		f.run(t, 1, resume...) // An accepted generation must never dispatch twice.
		digest = sourcecontract.Digest([]byte(patch))
		f.checkCheckpoint(t, generation, digest)
		helper.results = append(helper.results, model.HoldResult{Generation: generation, OperationID: fmt.Sprintf("cycle-%d", generation), Outcome: "failed", ExitCode: 1})
		helper.generation++ // The authored command failed again in the same Pod.
		helper.running = false
	}
	if helper.reruns != 2 || helper.execs != 4 || helper.Deletes != 0 {
		t.Fatal("hold chain repeated dispatch or replaced Pod", helper)
	}
	f.finish(t, helper, digest)
}

type productionChain struct{ status *heldStatusFixture }

func productionHoldChain(t *testing.T, pvc bool, storage string) (*productionChain, *productionHelper) {
	t.Helper()
	delivery := newDeliveryFixture(t)
	document, err := os.ReadFile("../../internal/argojob/testdata/colors-artifacts-build.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if pvc {
		document = []byte(strings.Replace(string(document), "spec:\n", "spec:\n  volumeClaimGC: {strategy: OnWorkflowCompletion}\n  volumeClaimTemplates:\n    - metadata: {name: work}\n      spec:\n        accessModes: [ReadWriteOnce]\n        resources: {requests: {storage: 1Gi}}\n", 1))
	}
	config, w := prepareHoldWorkflow(t, delivery, io.Discard, holdWorkflowFixture{document: string(document)})
	configurePatchChannels(t, &config, w, delivery.o.c.clock.Now)
	installProductionNodes(t, w, delivery.o.c.clock.Now())
	pods := config.Pods.(*argofake.Pods)
	for _, n := range w.Status.Nodes {
		if n.TemplateName == "unit" {
			pods.Object.Annotations["workflows.argoproj.io/node-id"] = n.ID
			pods.Object.Annotations["workflows.argoproj.io/node-name"] = n.Name
		}
	}
	pods.Object.Spec.Containers = []core.Container{{Name: "main"}}
	helper := &productionHelper{Pods: pods, generation: 1, since: delivery.o.c.clock.Now()}
	pods.ExecFunc = helper.exec
	config.Pods = helper
	// This is the controller's actual non-template parameter substitution.
	for i, env := range w.Spec.TemplateDefaults.Container.Env {
		if env.Name == "BUILD_VERSION" {
			w.Spec.TemplateDefaults.Container.Env[i].Value = "branch"
		}
	}
	inline := w.DeepCopy()
	productionNodeStorage(t, &config, w, storage)
	f := heldStatusFor(t, delivery.o, config, "abcdef1234567890abcdef1234567890")
	saveProductionReceipts(t, f, inline)
	trackProductionLog(t, f, pods)
	return &productionChain{status: f}, helper
}

func trackProductionLog(t *testing.T, f *heldStatusFixture, pods *argofake.Pods) {
	t.Helper()
	p := pods.Object
	entry := runlog.ContainerLog{NodeID: p.Annotations["workflows.argoproj.io/node-id"], Step: "[2].unit", PodUID: string(p.UID), PodName: p.Name, Namespace: p.Namespace, Container: "main", Main: true, State: runlog.Following}
	saveReaderStep(t, serverLogs{f.owner}, f.run, stepmodel.RunStep{Path: entry.Step, Name: "unit", Status: stepmodel.StepRunning, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: entry.NodeID, PodName: entry.PodName, Status: stepmodel.StepRunning}}})
	if err := f.owner.c.logs.Track(t.Context(), f.run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
}

func (f *productionChain) checkLiveLog(t *testing.T) {
	t.Helper()
	raw := heldStatusTool(t, liveLogAPI(t, f.status.svc.Bindings()), "run_logs", apicontract.RunLogsArgs{ID: f.status.run.ID, Step: "[2].unit", Pattern: new("original failure"), Limit: new(1)})
	var result apicontract.LogResult
	if err := json.Unmarshal(raw, &result); err != nil || result.Content != "unit: original failure\n" || !result.Meta.LivePreview {
		t.Fatal("selected held log lost failure bytes", result, err)
	}
}

type productionNodes struct {
	uid   string
	nodes wf.Nodes
}

func (p productionNodes) Get(ctx context.Context, uid, version string) (wf.Nodes, error) {
	if uid != p.uid || version != "captured-nodes-v1" {
		return nil, fmt.Errorf("offload read lost Workflow UID or snapshot version")
	}
	return p.nodes.DeepCopy(), ctx.Err()
}

func productionNodeStorage(t *testing.T, config *argojob.Config, w *wf.Workflow, storage string) {
	t.Helper()
	switch storage {
	case "compressed":
		raw, err := json.Marshal(w.Status.Nodes)
		if err != nil {
			t.Fatal(err)
		}
		w.Status.CompressedNodes = file.CompressEncodeString(t.Context(), string(raw))
		w.Status.Nodes = nil
	case "offloaded":
		config.OffloadedNodes = productionNodes{uid: string(w.UID), nodes: w.Status.Nodes.DeepCopy()}
		w.Status.OffloadNodeStatusVersion, w.Status.Nodes = "captured-nodes-v1", nil
	}
}

func installProductionNodes(t *testing.T, w *wf.Workflow, now time.Time) {
	t.Helper()
	raw, err := os.ReadFile("../../internal/argojob/testdata/colors-live-workflow.json")
	if err != nil {
		t.Fatal(err)
	}
	var captured wf.Workflow
	if err := json.Unmarshal(raw, &captured); err != nil {
		t.Fatal(err)
	}
	w.Status = captured.Status
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowRunning, meta.Time{}
	w.Status.StartedAt = meta.NewTime(now.Add(-time.Minute))
	for id, node := range w.Status.Nodes {
		node.Name = strings.ReplaceAll(node.Name, captured.Name, w.Name)
		node.StartedAt = w.Status.StartedAt
		if !node.FinishedAt.IsZero() {
			node.FinishedAt = meta.NewTime(now.Add(-30 * time.Second))
		}
		if node.Phase == wf.NodeFailed {
			node.Phase, node.FinishedAt, node.Outputs = wf.NodeRunning, meta.Time{}, nil
		}
		w.Status.Nodes[id] = node
	}
}

func saveProductionReceipts(t *testing.T, f *heldStatusFixture, w *wf.Workflow) {
	t.Helper()
	var nodes []stateport.Node
	for _, n := range w.Status.Nodes {
		if n.Type == wf.NodeTypePod && n.Phase == wf.NodeSucceeded {
			nodes = append(nodes, stateport.Node{NodeID: n.ID, Path: strings.TrimPrefix(n.Name, w.Name), Attempt: 1, Status: stepmodel.StepPassed})
		}
	}
	sequence, err := f.owner.c.store.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: f.run.ID, Nodes: len(nodes)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.owner.c.store.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: f.run.ID, Sequence: sequence, Nodes: nodes}); err != nil {
		t.Fatal(err)
	}
}

func (f *productionChain) run(t *testing.T, want int, words ...string) []byte {
	t.Helper()
	status := f.status
	// Reuse the API only while the fixture keeps the service it was built for.
	app := func() application {
		status.cliMu.Lock()
		defer status.cliMu.Unlock()
		if status.cliFor != status.svc {
			caller := status.caller()
			caller.CredentialID = "operator"
			status.cli, _, _ = fixtureCaller(t, status.svc.Bindings(), caller)
			status.cliFor = status.svc
		}
		return status.cli
	}()
	var out, diagnostic bytes.Buffer
	app.in, app.out, app.diagnostic = strings.NewReader(""), &out, &diagnostic
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if code := app.run(ctx, words); code != want {
		t.Fatal("CLI hold chain", words, code, out.String(), diagnostic.String())
	}
	return out.Bytes()
}

// readUntil interrupts a follow once it has printed text. A follow of a held
// step never ends by itself; the limit only stops a hang.
func (f *productionChain) readUntil(t *testing.T, text string, words ...string) {
	t.Helper()
	caller := f.status.caller()
	caller.CredentialID = "operator"
	app, out, diagnostic := fixtureCaller(t, f.status.svc.Bindings(), caller)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	app.out = writeFunc(func(p []byte) (int, error) {
		n, err := out.Write(p)
		if strings.Contains(out.String(), text) {
			cancel()
		}
		return n, err
	})
	if code := app.run(ctx, words); code != 130 {
		t.Fatal("CLI follow did not show the text", words, code, out.String(), diagnostic.String())
	}
}

type writeFunc func([]byte) (int, error)

func (w writeFunc) Write(p []byte) (int, error) { return w(p) }

func (f *productionChain) listAndWait(t *testing.T, generation int64) model.LiveHold {
	t.Helper()
	f.status.observe(t)
	var page apicontract.HoldPage
	if err := json.Unmarshal(f.run(t, 0, "run", "hold", "list", f.status.run.ID, "--json"), &page); err != nil || len(page.Holds) != 1 {
		t.Fatal("captured graph lost the live hold", page, err)
	}
	h := page.Holds[0]
	if h.Step != "[2].unit" || !h.Actionable || h.Generation != generation || h.PodUID != "held-pod-uid" {
		t.Fatal("wrong attempt selected from captured graph", h)
	}
	var waited apicontract.WaitResult
	if err := json.Unmarshal(f.run(t, 0, "run", "wait", f.status.run.ID, "--until", "held", "--json"), &waited); err != nil || waited.TimedOut || waited.Run == nil || waited.Run.DisplayReason != "held for a fix" {
		t.Fatal("hold list and wait disagree", waited, err)
	}
	return h
}

func (f *productionChain) readPatch(t *testing.T, step string) string {
	t.Helper()
	var body strings.Builder
	digest, offset := "", int64(0)
	for {
		words := []string{"run", "patch", f.status.run.ID, "--step", step, "--max-bytes", "64", "--json"}
		if digest != "" {
			words = append(words, "--sha256", digest, "--byte-offset", strconv.FormatInt(offset, 10))
		}
		page, raw := f.patchPage(t, words)
		if digest != "" && digest != page.SHA256 {
			t.Fatal("patch paging mixed snapshots", page)
		}
		body.Write(raw)
		digest = page.SHA256
		if page.Complete {
			break
		}
		if page.NextByteOffset == nil || *page.NextByteOffset <= offset {
			t.Fatal("patch paging did not advance", page)
		}
		offset = *page.NextByteOffset
	}
	if sourcecontract.Digest([]byte(body.String())) != digest {
		t.Fatal("exported patch digest mismatch")
	}
	return body.String()
}

func (f *productionChain) patchPage(t *testing.T, words []string) (apicontract.RunPatch, []byte) {
	t.Helper()
	var page apicontract.RunPatch
	if err := json.Unmarshal(f.run(t, 0, words...), &page); err != nil {
		t.Fatal(err)
	}
	if !page.Available || page.BaseCommit != *f.status.run.CommitSHA {
		t.Fatal("patch paging lost base commit or bytes", page)
	}
	return page, []byte(page.Patch)
}

func (f *productionChain) checkCheckpoint(t *testing.T, generation int64, digest string) {
	t.Helper()
	r, err := f.status.owner.c.store.Run(t.Context(), f.status.run.ID)
	if err != nil || r.Assistance.Count != generation || !r.Origin.HasAssistance() || !r.Origin.Assisted || r.Assistance.Patch.Digest != digest || r.Assistance.Patch.State != "sealed" {
		t.Fatal("resume lost assistance evidence or exported patch", r.Assistance, r.Origin, err)
	}
}

func (f *productionChain) finish(t *testing.T, helper *productionHelper, digest string) {
	t.Helper()
	// Simulate the final native verdict after the second explicit rerun. Keep
	// real reconciliation, store finalization and public status projection.
	helper.generation = 2
	last := &helper.results[len(helper.results)-1]
	last.Outcome, last.ExitCode = "passed", 0
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: f.status.run.ID, Step: "[2].unit", NodeID: helper.Object.Annotations["workflows.argoproj.io/node-id"], PodUID: string(helper.Object.UID), Generation: 2}, State: "passed", Results: helper.results}
	if err := f.status.svc.ReconcileHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	r, err := f.status.owner.c.store.Run(t.Context(), f.status.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.status.owner.c.store.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	f.checkFinishedViews(t, digest)
	r, err = f.status.owner.c.store.Run(t.Context(), r.ID)
	if err != nil || !r.Origin.HasAssistance() || len(r.Assistance.Cycles) != 2 {
		t.Fatal("passing assisted run lost its cycle history or evidence exclusion", r.Assistance, r.Origin, err)
	}
	for i, outcome := range []string{"failed", "passed"} {
		cycle := r.Assistance.Cycles[i]
		if cycle.Outcome != outcome || cycle.Exit == nil || *cycle.Exit != 1-i {
			t.Fatal("authored command result confused with inspection exit", cycle)
		}
	}
}

func (f *productionChain) checkFinishedViews(t *testing.T, digest string) {
	t.Helper()
	var waited apicontract.WaitResult
	if err := json.Unmarshal(f.run(t, 0, "run", "wait", f.status.run.ID, "--json"), &waited); err != nil || waited.TimedOut || waited.Run == nil {
		t.Fatal("finished wait lost final patch digest", waited, err)
	}
	var record apicontract.RunRecord
	if err := json.Unmarshal(f.run(t, 0, "run", "get", f.status.run.ID, "--json"), &record); err != nil {
		t.Fatal(err)
	}
	for _, summary := range []stepmodel.RunSummary{*waited.Run, record.RunSummary} {
		if summary.Status != stepmodel.RunPassed || summary.AssistPatch == nil || summary.AssistPatch.PatchDigest != digest {
			t.Fatal("final status lost exported patch digest", summary)
		}
	}
}

type productionHelper struct {
	*argofake.Pods
	generation    int64
	since         time.Time
	running       bool
	execs, reruns int
	results       []model.HoldResult
}

func (p *productionHelper) Logs(context.Context, string, core.PodLogOptions) (io.ReadCloser, error) {
	p.Opens++
	return io.NopCloser(strings.NewReader("unit: original failure\noberth-hold: command exited 1\n")), nil
}

func (p *productionHelper) exec(_ context.Context, q argojob.ExecRequest) error {
	id := ""
	for i, word := range q.Command {
		if word == "--operation-id" {
			id = q.Command[i+1]
		}
	}
	state, code := "held", 0
	if p.running {
		state = "rerunning"
	}
	switch q.Command[1] {
	case "exec":
		p.execs++
		state = "exit"
		if q.Command[len(q.Command)-1] == "exit 7" {
			code = 7
		}
	case "preview", "capture":
		state = "exit"
		file := assistpatch.File{Data: []byte(fmt.Sprintf("fix %d\n", p.generation))}
		capture := assistpatch.Capture{Changes: map[string]assistpatch.Change{fmt.Sprintf("fix-%d.txt", p.generation): {File: file}}}
		if err := json.NewEncoder(q.Out).Encode(capture); err != nil {
			return err
		}
	case "rerun":
		p.reruns++
		p.running, state = true, "rerunning"
	}
	_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
	return json.NewEncoder(q.Err).Encode(map[string]any{"t": state, "code": code, "generation": p.generation, "operation_id": id, "original_exit": 1, "heldSince": p.since, "offered_at": p.since, "ttl": 1200, "remaining_ms": 60000, "results": p.results})
}
