package argojob

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilexec "k8s.io/client-go/util/exec"
	"k8s.io/utils/clock"
)

type patchPods struct {
	runtimes map[string]holdRuntime
	owners   map[string]*holdOwner
}

func (p *patchPods) Get(context.Context, string, meta.GetOptions) (*core.Pod, error) {
	return nil, fmt.Errorf("unexpected get")
}
func (p *patchPods) Logs(context.Context, string, core.PodLogOptions) (io.ReadCloser, error) {
	return nil, fmt.Errorf("unexpected logs")
}
func (p *patchPods) Exec(ctx context.Context, q ExecRequest) error {
	r, ok := p.runtimes[q.Pod]
	if !ok {
		return fmt.Errorf("unknown Pod")
	}
	code := r.client(ctx, q.Command[1:], HoldIO{In: q.In, Out: q.Out, Err: q.Err})
	if code != 0 {
		return utilexec.CodeExitError{Code: code, Err: fmt.Errorf("helper exit %d", code)}
	}
	return nil
}

type patchFixture struct {
	e         *Executor
	runs      *statefake.Runs
	pods      *patchPods
	binding   nativebinding.RunBinding
	base      []byte
	b         sourcecontract.Binding
	omitted   map[string]int64
	holdClock func(*holdTestClock)
}

func patchArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, p := range assistpatch.Paths(files) {
		v := files[p]
		if err := tw.WriteHeader(&tar.Header{Name: p, Typeflag: tar.TypeReg, Mode: 0444, Size: int64(len(v))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func newPatchFixture(t *testing.T) *patchFixture {
	t.Helper()
	f := &patchFixture{runs: statefake.NewRuns(func() time.Time { return time.Unix(100, 0) }), pods: &patchPods{runtimes: map[string]holdRuntime{}, owners: map[string]*holdOwner{}}}
	f.base = patchArchive(t, map[string]string{"a": "C a\n", "b": "C b\n", ".git/config": "poisoned git config"})
	f.b = sourcecontract.Binding{Template: "leaf", Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}, Revision: sourcecontract.Revision{Repository: "forge/org/repo", Commit: strings.Repeat("a", 40)}}
	f.binding = nativebinding.RunBinding{RunID: "patch-run", Workflow: nativebinding.Object{Namespace: "runs", Name: "workflow", UID: "native"}, Revision: f.b.Revision}
	r := stateport.Run{Revision: 1, Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}, WorkflowName: "workflow", WorkflowUID: "native"}, Admission: admissioncontract.PreparedView{SourceBindings: []sourcecontract.Binding{f.b}, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "a", Template: "leaf"}, {Path: "b", Template: "leaf"}}}}}
	r.ID = "patch-run"
	r.Admission.Identity.Namespace = "runs"
	r.Status = stepmodel.RunRunning
	body, err := json.Marshal(r.Admission)
	if err != nil {
		t.Fatal(err)
	}
	r.Admission = admissioncontract.PreparedView{}
	if err = json.Unmarshal(body, &r.Admission); err != nil {
		t.Fatal(err)
	}
	f.runs.SeedRun(r)
	logs, err := runlog.Open(t.Context(), t.TempDir(), 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logs.Close() })
	f.e = newTestExecutor(t, Config{Now: func() time.Time { return time.Unix(100, 0) }, Runs: f.runs, Pods: f.pods, Infrastructure: logs, AssistSource: func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		tree := map[string]int64{}
		gz, err := gzip.NewReader(bytes.NewReader(f.base))
		if err != nil {
			t.Fatal(err)
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if h.Name != ".git" && !strings.HasPrefix(h.Name, ".git/") {
				tree[h.Name] = 0100644
			}
		}
		for p, mode := range f.omitted {
			tree[p] = mode
		}
		return io.NopCloser(bytes.NewReader(f.base)), tree, nil
	}})
	return f
}
func (f *patchFixture) hold(t *testing.T, name string, archive []byte, manifest []byte) (model.LiveHold, string) {
	t.Helper()
	root := unpackPatchArchive(t, archive)
	var err error
	r, testClock := testHoldRuntime(t)
	if f.holdClock != nil {
		f.holdClock(testClock)
	}
	// This fixture uses real Unix sockets; their deadlines need a live clock.
	r.now = clock.RealClock{}.Now
	r.sourceRoot = root
	r.submittedRoot = submittedTestRoot(t, root)
	old := r.env
	r.env = func(k string) string {
		if k == "OBERTH_HOLD_SOURCE" {
			return "1"
		}
		if k == "OBERTH_HOLD_POD_UID" {
			return "uid-" + name
		}
		return old(k)
	}
	if len(manifest) == 0 {
		manifest, err = assistpatch.Empty().Manifest(f.binding.RunID, f.b.Revision.Commit, "native", "uid-"+name).Encode()
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(r.root, assistpatch.ManifestFile), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	owner, _ := startTestHoldOwner(t, r)
	if owner.captureErr != nil {
		t.Fatal(owner.captureErr)
	}
	f.pods.runtimes[name] = r
	f.pods.owners[name] = owner
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: f.binding.RunID, Step: name, NodeID: name, PodUID: "uid-" + name, Generation: 1}, PodName: name, State: "held"}
	f.recordManifest(t, h, sourcecontract.Digest(manifest))
	current, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	err = f.runs.Assist(t.Context(), stateport.Action{Actor: "fixer"}, stateport.HoldAction{RunID: h.RunID, Revision: current.Revision, Step: name, NodeID: name, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: "native", Generation: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return h, root
}

func (f *patchFixture) recordManifest(t *testing.T, h model.LiveHold, digest string) {
	t.Helper()
	logs := f.e.config.Infrastructure.(*runlog.Store)
	now := f.e.config.Now()
	err := logs.RecordInfrastructure(t.Context(), runlog.InfrastructureReceipt{RunID: h.RunID, WorkflowUID: "native", NodeID: h.NodeID, Step: h.Step, PodUID: h.PodUID, Kind: "source", StartedAt: now, FinishedAt: now, Delivered: true, AssistManifestKnown: true, AssistManifestDigest: digest})
	if err != nil {
		t.Fatal(err)
	}
}
func (f *patchFixture) fold(t *testing.T, h model.LiveHold) error {
	t.Helper()
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{h.NodeID: {TemplateName: "leaf"}}}}
	return f.e.foldHeldPatch(t.Context(), HoldResumeRequest{Binding: f.binding, Hold: h}, w)
}
func (f *patchFixture) deliver(t *testing.T, pod string) ([]byte, []byte) {
	t.Helper()
	r, err := f.runs.Run(t.Context(), "patch-run")
	if err != nil {
		t.Fatal(err)
	}
	stage, err := f.e.AssistStage(t.Context(), AssistDelivery{AssistRequested: true, RunID: r.ID, Namespace: "runs", Workflow: "workflow", UID: "native", PodUID: "uid-" + pod}, f.b, io.NopCloser(bytes.NewReader(f.base)))
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Body.Close()
	body, err := io.ReadAll(stage.Body)
	if err != nil {
		t.Fatal(err)
	}
	return body, stage.Manifest
}

func unpackPatchArchive(t *testing.T, archive []byte) string {
	t.Helper()
	root := t.TempDir()
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(root, h.Name)
		if err = os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(p, b, 0644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func workspaceGitProbe(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	probe := filepath.Join(dir, "called")
	binary := filepath.Join(dir, "git")
	if err := testwait.WriteExecutable(binary, []byte("#!/bin/sh\nprintf touched > \"$OBERTH_ASSIST_GIT_PROBE\"\nexit 77\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBERTH_ASSIST_GIT_PROBE", probe)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return probe
}

func checkCombinedPatch(t *testing.T, f *patchFixture, probe string) {
	t.Helper()
	err := f.e.patches.With(t.Context(), "patch-run", func(s *assistpatch.State, _ bool) error {
		if !bytes.Contains(s.Patch, []byte("+fix a")) || !bytes.Contains(s.Patch, []byte("+fix b")) {
			t.Fatal("combined patch omitted fix", string(s.Patch))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(probe); !os.IsNotExist(err) {
		t.Fatal("capture invoked workspace Git", err)
	}
}
