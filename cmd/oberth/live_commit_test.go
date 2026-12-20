package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

const liveFixSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

type liveFixGit struct{ service.Git }

func (liveFixGit) ResolveRef(_ context.Context, _, ref string) (gitport.Ref, error) {
	return gitport.Ref{Name: ref, ObjectSHA: liveFixSHA, CommitSHA: liveFixSHA}, nil
}

func (liveFixGit) ResumeAncestor(context.Context, string, string, string) (bool, error) {
	return true, nil
}

type liveFixAdmission struct{ service.Starter }

func (liveFixAdmission) PrepareHeldCommit(_ context.Context, q service.ResumeRequest) ([]sourcecontract.Binding, error) {
	b := q.Run.Admission.SourceBindings[0]
	b.Revision.Commit = q.Commit
	b.Export.Ref.ObjectSHA, b.Export.Ref.CommitSHA = q.Commit, q.Commit
	return []sourcecontract.Binding{b}, nil
}

type parkedFixAuthority struct {
	patchChannelAuthority
	deny *atomic.Bool
}

func (a parkedFixAuthority) KeyPolicy(context.Context, actor.Actor) (service.KeyPolicy, error) {
	if a.deny.Load() {
		return service.KeyPolicy{}, publicerr.New(publicerr.Forbidden, "Push permission revoked.", "Use an authorized push identity.", nil)
	}
	return service.KeyPolicy{Agent: true}, nil
}

type liveFixFixture struct {
	deliveryFixture
	native         *argojob.Executor
	svc            *service.Service
	run            stateport.Run
	hold           model.LiveHold
	caller         apicontract.Caller
	config         argojob.Config
	launches       int
	stages         int
	base, fix      map[string]assistpatch.File
	stopAfterStage bool
	loseReply      bool
	dropDispatch   bool
	denyPush       atomic.Bool
}

func TestLiveCommitCLIAndMCPRecordServerPatch(t *testing.T) {
	for _, transport := range []string{"CLI", "MCP"} {
		t.Run(transport, func(t *testing.T) {
			f := newLiveFixFixture(t, false)
			f.park(t)
			f.priorOverlay(t)
			f.loseReply = transport == "MCP"
			result := f.resume(t, transport)
			if result.Run != f.run.ID || result.Cycle != 2 || f.launches != 1 || f.stages != 1 {
				t.Fatal("live repair did not use one dispatch on the original run", result, f.launches, f.stages)
			}
			f.verifyRestartedPatch(t)
		})
	}
}

func TestLiveCommitResumeLogNamesStagedCommit(t *testing.T) {
	f := newLiveFixFixture(t, false)
	f.park(t)
	f.priorOverlay(t)
	f.resume(t, "CLI")
	body, _, err := f.o.c.logs.Read(t.Context(), f.run.ID, runlog.ReadRequest{
		Selector: runlog.Selector{Step: f.hold.Step}, Filter: runlog.Filter{Limit: 100},
	})
	if err != nil || !bytes.Contains(body, []byte("- resume commit: "+liveFixSHA+"\n")) || bytes.Contains(body, []byte("patch sha256 ")) {
		t.Fatalf("commit resume log: %s (%v)", body, err)
	}
}

// A dispatch that never reached the helper leaves the hold open. The caller's
// next identical request must run the recorded fix, not refuse until release.
func TestLiveCommitRepeatsDispatchThatNeverArrived(t *testing.T) {
	f := newLiveFixFixture(t, false)
	f.park(t)
	f.priorOverlay(t)
	f.dropDispatch = true
	q := apicontract.RunResumeArgs{ID: f.run.ID, Commit: liveFixSHA, Step: f.hold.Step, PodUID: f.hold.PodUID, HoldGeneration: f.hold.Generation}
	server := liveLogAPI(t, f.svc.Bindings())
	synctest.Test(t, func(t *testing.T) {
		if reply, refused := heldStatusToolReply(t, server, "run_resume", q); !refused || f.launches != 0 || !bytes.Contains(reply, []byte("resume recorded without dispatch proof")) {
			t.Fatal("lost dispatch was not reported", string(reply), f.launches)
		}
		f.denyPush.Store(true)
		if reply, refused := heldStatusToolReply(t, server, "run_resume", q); !refused || f.launches != 0 {
			t.Fatal("a revoked key repeated the dispatch", string(reply), f.launches)
		}
		f.denyPush.Store(false)
		if reply, refused := heldStatusToolReply(t, server, "run_resume", q); refused || f.launches != 1 {
			t.Fatal("the recorded fix can no longer run", string(reply), f.launches)
		}
	})
	f.verifyRestartedPatch(t)
}

func TestLiveCommitStopAfterStagingPreventsDispatch(t *testing.T) {
	f := newLiveFixFixture(t, false)
	f.park(t)
	f.stopAfterStage = true
	q := apicontract.RunResumeArgs{ID: f.run.ID, Commit: liveFixSHA, Step: f.hold.Step, PodUID: f.hold.PodUID, HoldGeneration: f.hold.Generation}
	reply, refused := heldStatusToolReply(t, liveLogAPI(t, f.svc.Bindings()), "run_resume", q)
	if !refused || f.stages != 1 || f.launches != 0 {
		t.Fatal("stop failed to fence the staged commit", string(reply), f.stages, f.launches)
	}
	r, err := f.o.c.store.Run(t.Context(), f.run.ID)
	requireLiveFix(t, err)
	if r.Assistance.Patch.Version != 0 || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].FixSHA != "" {
		t.Fatal("stop allowed a commit-backed checkpoint link", r.Assistance)
	}
}

func TestLiveCommitBeforeSecretRequiresPushPermission(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		t.Run(fmt.Sprint(allowed), func(t *testing.T) {
			f := newLiveFixFixture(t, true)
			f.park(t)
			f.priorOverlay(t)
			f.denyPush.Store(!allowed)
			q := apicontract.RunResumeArgs{ID: f.run.ID, Commit: liveFixSHA, Step: f.hold.Step, PodUID: f.hold.PodUID, HoldGeneration: f.hold.Generation}
			reply, refused := heldStatusToolReply(t, liveLogAPI(t, f.svc.Bindings()), "run_resume", q)
			if allowed {
				r, err := f.o.c.store.Run(t.Context(), f.run.ID)
				requireLiveFix(t, err)
				if refused || f.launches != 1 || len(r.Admission.Grants) != 1 || r.Admission.Grants[0].Path != "test/key" {
					t.Fatal("authorized repair lost its sealed secret grant", string(reply), r.Admission.Grants, f.launches)
				}
			} else if !refused || f.launches != 0 || f.stages != 0 || !bytes.Contains(reply, []byte("Push permission revoked.")) {
				t.Fatal("denied key reached a later secret step", string(reply), f.launches, f.stages)
			}
		})
	}
}

func liveFixWorkflow(secret bool) holdWorkflowFixture {
	input := holdWorkflowFixture{document: patchChannelWorkflow}
	if !secret {
		return input
	}
	input.document = strings.Replace(input.document, "  entrypoint: build\n  templates:\n", `  entrypoint: group
  templates:
    - name: group
      dag:
        tasks:
          - {name: build, template: build}
          - {name: secret, template: secret, dependencies: [build]}
`, 1) + `    - name: secret
      metadata:
        annotations: {oberth.ci/secret-paths: test/key}
      container:
        image: oberth.ci/test:1
        command: [oberth, secretstore, exec, --, 'true']
`
	input.grants = []admissioncontract.GrantEvidence{{Repository: "origin/team/repo", File: ".oberth/build.yaml", Step: "secret", Kind: "secret", Path: "test/key", Revision: "1", State: admissioncontract.StateVerified}}
	return input
}

func bindLiveFixDAG(workflow *wf.Workflow, pods *argofake.Pods) {
	root := wf.NodeStatus{ID: workflow.Name, Name: workflow.Name, TemplateName: "group", Type: wf.NodeTypeDAG, Phase: wf.NodeRunning}
	held := workflow.Status.Nodes["node"]
	held.Name, held.DisplayName, held.BoundaryID = workflow.Name+".build", "build", root.ID
	root.Children = []string{held.ID}
	workflow.Status.Nodes = wf.Nodes{root.ID: root, held.ID: held}
	pods.Object.Annotations["workflows.argoproj.io/node-name"] = held.Name
}

func newLiveFixFixture(t *testing.T, laterSecret bool) *liveFixFixture {
	t.Helper()
	f := &liveFixFixture{deliveryFixture: newDeliveryFixture(t)}
	o := f.o
	config, workflow := prepareHoldWorkflow(t, f.deliveryFixture, io.Discard, liveFixWorkflow(laterSecret))
	configurePatchChannels(t, &config, workflow, o.c.clock.Now)
	config.Logs = o.c.logs
	if laterSecret {
		bindLiveFixDAG(workflow, config.Pods.(*argofake.Pods))
	}
	config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(filepath.Dir(o.c.config.DatabaseFile), "assist-patches"))
	f.configureSource(t, &config)
	f.configureExec(t, &config)
	f.config = config
	f.native = newTestExecutor(t, config)
	db := o.c.store
	var err error
	f.run, err = db.Run(t.Context(), "abcdef1234567890abcdef1234567890")
	requireLiveFix(t, err)
	observation := &heldStatusFixture{owner: o, config: config, run: f.run}
	pod := config.Pods.(*argofake.Pods).Object
	saveReaderStep(t, serverLogs{o}, f.run, stepmodel.RunStep{
		Path: f.run.Admission.Plan.Entries[0].Path, Name: "build", Status: stepmodel.StepRunning, AttemptCount: 1,
		Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: f.run.Origin.NativeUID()},
		Attempts:   []stepmodel.StepAttempt{{NodeID: "node", PodName: pod.Name, Status: stepmodel.StepRunning}},
	})
	observation.observe(t)
	svc, err := service.New(t.Context(), service.Config{Publications: db, Promotions: db, MovingGit: o.cache,
		HoldStore: db, Holds: heldRuns{heldStatusNative{holdNative: f.native, fixture: observation}}, Runs: db, Authority: parkedFixAuthority{deny: &f.denyPush}, Catalog: db, Events: db,
		Git: liveFixGit{o}, Source: liveFixSource{serviceSource{o.wiring, "refs/heads/main"}}, Exec: o, Starter: liveFixAdmission{o.wiring}, Logs: serverLogs{o},
		Now: o.c.clock.Now, NewID: func() string { return "commit-repair" }, AfterFunc: func(d time.Duration, fn func()) service.Timer { return time.AfterFunc(d, fn) }, OnError: func(err error) { t.Error(err) }})
	if err != nil {
		t.Fatal(err)
	}
	f.svc = svc
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	f.caller = apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}, CredentialID: "operator"}
	holds, err := observation.published().LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal("missing live hold", holds, err)
	}
	f.hold = holds[0]
	return f
}

func (f *liveFixFixture) park(t *testing.T) {
	t.Helper()
	d, err := f.svc.Decide(t.Context(), service.RefUpdate{ID: "parked-fix", Repo: f.run.Repo, Ref: f.run.Ref, PreviousSHA: f.run.ObjectSHA, ObjectSHA: liveFixSHA, CommitSHA: liveFixSHA, Actor: f.caller.Actor})
	if err != nil || d.Action != "parked" {
		t.Fatal("push did not park", d, err)
	}
	receipt, err := f.svc.Accept(t.Context(), stateport.BatchAcceptance{ReceiveID: d.Request.ReceiveID, Repository: f.run.Repo, Actor: d.Request.Actor, Received: []model.CIRequest{d.Request}})
	if err != nil || len(receipt.Runs) != 0 {
		t.Fatal("parked push accepted a run", receipt, err)
	}
}

func (f *liveFixFixture) configureSource(t *testing.T, config *argojob.Config) {
	t.Helper()
	f.base = map[string]assistpatch.File{"delete": {Data: []byte("gone\n")}, "binary": {Data: []byte{0, 1}}, "mode": {Data: []byte("same\n")}}
	f.fix = map[string]assistpatch.File{"binary": {Data: []byte{0, 2}}, "mode": {Data: []byte("same\n"), Exec: true}, "new": {Data: []byte("committed\n")}}
	old, oldTree := fixtureCommitArchive(t, f.base)
	newer, fixTree := fixtureCommitArchive(t, f.fix)
	config.AssistSource = func(_ context.Context, b sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		if b.Revision.Commit == liveFixSHA {
			return fixtureArchiveBody{bytes.NewReader(newer)}, fixTree, nil
		}
		return fixtureArchiveBody{bytes.NewReader(old)}, oldTree, nil
	}
	config.AssistChanges = func(_ context.Context, _ sourcecontract.Revision, _ string, _ int) (map[string]bool, error) {
		return map[string]bool{"delete": true, "binary": true, "mode": true, "new": true}, nil
	}
}

type fixtureArchiveBody struct{ *bytes.Reader }

func (fixtureArchiveBody) Close() error { return nil }

func fixtureCommitArchive(t *testing.T, files map[string]assistpatch.File) ([]byte, map[string]int64) {
	t.Helper()
	var data bytes.Buffer
	z := gzip.NewWriter(&data)
	tarball := tar.NewWriter(z)
	tree := map[string]int64{}
	for _, p := range assistpatch.Paths(files) {
		file := files[p]
		mode := int64(0444)
		tree[p] = 0100644
		if file.Exec {
			mode = 0555
			tree[p] = 0100755
		}
		requireLiveFix(t, tarball.WriteHeader(&tar.Header{Name: p, Typeflag: tar.TypeReg, Mode: mode, Size: int64(len(file.Data))}))
		_, err := tarball.Write(file.Data)
		requireLiveFix(t, err)
	}
	requireLiveFix(t, tarball.Close())
	requireLiveFix(t, z.Close())
	return data.Bytes(), tree
}

func (f *liveFixFixture) configureExec(t *testing.T, config *argojob.Config) {
	t.Helper()
	pods := config.Pods.(*argofake.Pods)
	transport := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		id, kind := readArg(q.Command, "--operation-id"), "held"
		switch q.Command[1] {
		case "status":
			if id == "" {
				return transport(ctx, q)
			}
			if f.launches > 0 {
				kind = "rerunning"
			}
		case "stage-commit":
			f.receiveStage(ctx, t, q)
			kind = "exit"
		case "rerun":
			if f.dropDispatch {
				f.dropDispatch = false
				return io.ErrUnexpectedEOF
			}
			f.launches++
			f.assertDispatchRecorded(t, ctx, id)
			if f.loseReply {
				return io.ErrUnexpectedEOF
			}
			kind = "rerunning"
		default:
			t.Fatal("commit repair used Pod patch bytes", q.Command)
		}
		_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":%q,\"generation\":1,\"operation_id\":%q}\n", kind, id)
		return err
	}
}

func (f *liveFixFixture) receiveStage(ctx context.Context, t *testing.T, q argojob.ExecRequest) {
	t.Helper()
	if sha := readArg(q.Command, "--fix-sha"); sha != liveFixSHA || q.In == nil {
		t.Fatal("staging lost its exact fix checkout", q.Command)
	}
	n, err := io.Copy(io.Discard, q.In)
	if err != nil || n <= 0 {
		t.Fatal("empty checkout upload", n, err)
	}
	f.stages++
	if f.stopAfterStage {
		run, err := f.o.c.store.Run(ctx, f.run.ID)
		requireLiveFix(t, err)
		_, err = f.o.c.store.Cancel(ctx, stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: run.ID, Revision: run.Revision})
		requireLiveFix(t, err)
	}
}

func readArg(words []string, name string) string {
	for i := 0; i+1 < len(words); i++ {
		if words[i] == name {
			return words[i+1]
		}
	}
	return ""
}

func (f *liveFixFixture) assertDispatchRecorded(t *testing.T, ctx context.Context, id string) {
	t.Helper()
	r, err := f.o.c.store.Run(ctx, f.run.ID)
	requireLiveFix(t, err)
	cycles := r.Assistance.Cycles
	if len(cycles) == 0 || cycles[len(cycles)-1].FixSHA != liveFixSHA || !r.Origin.Assisted || !r.Origin.HasAssistance() || *r.CommitSHA == liveFixSHA || id != fmt.Sprintf("cycle-%d", cycles[len(cycles)-1].Sequence) {
		t.Fatal("native command preceded durable excluded fix", r.Assistance, r.Origin, id)
	}
	if r.Assistance.Patch.State != "sealed" || len(r.Assistance.Patch.Files) != 4 {
		t.Fatal("current patch was not replaced", r.Assistance.Patch)
	}
}

func (f *liveFixFixture) priorOverlay(t *testing.T) {
	t.Helper()
	db := f.o.c.store
	q := stateport.HoldAction{RunID: f.run.ID, NodeID: "prior-node", PodUID: "prior-pod", Step: f.hold.Step, Kind: "cycle", Revision: f.run.Revision,
		Cycle: &stateport.AssistCycleChange{Operation: "pickup", NativeUID: f.run.Origin.NativeUID(), Generation: 1}}
	a := stateport.Action{Actor: "operator"}
	requireLiveFix(t, db.Assist(t.Context(), a, q))
	r, err := db.Run(t.Context(), f.run.ID)
	requireLiveFix(t, err)
	q.Revision = r.Revision
	q.Cycle.Operation = "checkpoint"
	q.Cycle.BeforeDigest, q.Cycle.AfterDigest = assistpatch.EmptyChain(), strings.Repeat("e", 64)
	q.Cycle.Patch = &model.AssistPatch{State: "sealed", Digest: strings.Repeat("d", 64), Size: 1, Files: []string{"workspace-only"}}
	requireLiveFix(t, db.Assist(t.Context(), a, q))
}

func (f *liveFixFixture) resume(t *testing.T, transport string) apicontract.ResumeResult {
	t.Helper()
	q := apicontract.RunResumeArgs{ID: f.run.ID, Commit: liveFixSHA, Step: f.hold.Step, PodUID: f.hold.PodUID, HoldGeneration: f.hold.Generation}
	var raw []byte
	if transport == "CLI" {
		app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), f.caller)
		words := []string{"run", "resume", q.ID, q.Commit, "--step", q.Step, "--pod-uid", q.PodUID, "--hold-generation", "1", "--json"}
		if code := app.run(t.Context(), words); code != 0 {
			t.Fatal("live commit CLI refused", code, diagnostic.String(), out.String())
		}
		raw = out.Bytes()
	} else {
		server := liveLogAPI(t, f.svc.Bindings())
		synctest.Test(t, func(t *testing.T) {
			raw = heldStatusTool(t, server, "run_resume", q)
		})
	}
	var out apicontract.ResumeResult
	requireLiveFix(t, json.Unmarshal(raw, &out))
	return out
}

func (f *liveFixFixture) verifyRestartedPatch(t *testing.T) {
	t.Helper()
	reopened, err := store.Open(t.Context(), f.o.c.config.DatabaseFile, store.DefaultOptions(f.o.c.clock.Now))
	requireLiveFix(t, err)
	t.Cleanup(func() { _ = reopened.Close() })
	config := f.config
	config.Runs, config.Cache, config.Workflows, config.Pods = reopened, nil, nil, nil
	native := newTestExecutor(t, config)
	r, err := reopened.Run(t.Context(), f.run.ID)
	requireLiveFix(t, err)
	page, err := native.RunPatch(t.Context(), recordedRunBinding(r), assistpatch.ReadRequest{})
	requireLiveFix(t, err)
	if page.Patch == "" || sourcecontract.Digest([]byte(page.Patch)) != r.Assistance.Patch.Digest || strings.Contains(page.Patch, "workspace-only") {
		t.Fatal("restart did not read the recorded commit diff", page)
	}
	assertLiveFixPatchApplies(t, f.base, f.fix, page.Patch)
	if f.launches != 1 {
		t.Fatal("patch recovery redispatched the repair")
	}
}

func assertLiveFixPatchApplies(t *testing.T, base, expected map[string]assistpatch.File, patch string) {
	t.Helper()
	dir := t.TempDir()
	for path, f := range base {
		requireLiveFix(t, os.WriteFile(filepath.Join(dir, path), f.Data, 0644))
	}
	command := exec.CommandContext(t.Context(), "git", "apply", "--binary", "-")
	command.Dir, command.Stdin = dir, strings.NewReader(patch)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatal("recorded patch does not apply", string(out), err, patch)
	}
	entries, err := os.ReadDir(dir)
	requireLiveFix(t, err)
	if len(entries) != len(expected) {
		t.Fatal("patch left unexpected files", entries)
	}
	for path, f := range expected {
		name := filepath.Join(dir, path)
		info, err := os.Stat(name)
		requireLiveFix(t, err)
		body, err := os.ReadFile(name)
		requireLiveFix(t, err)
		if !bytes.Equal(body, f.Data) || (info.Mode()&0111 != 0) != f.Exec {
			t.Fatal("reconstructed tree differs", path, info.Mode())
		}
	}
}

func requireLiveFix(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
