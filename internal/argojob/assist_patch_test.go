package argojob

import (
	"bytes"
	"context"
	"fmt"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestAssistPatchAcrossPrivateSteps(t *testing.T) {
	probe := workspaceGitProbe(t)
	f := newPatchFixture(t)
	a, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("fix a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, a); err != nil {
		t.Fatal(err)
	}
	archive, m := f.deliver(t, "b")
	b, second := f.hold(t, "b", archive, m)
	got, err := os.ReadFile(filepath.Join(second, "a"))
	if err != nil || string(got) != "fix a\n" {
		t.Fatal("later private step lost earlier fix", string(got), err)
	}
	if err = os.WriteFile(filepath.Join(second, "a"), []byte("fix a refined\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(second, "b"), []byte("fix b\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err = f.fold(t, b); err != nil {
		t.Fatal(err)
	}
	r, err := f.runs.Run(t.Context(), "patch-run")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.Assistance.Patch.Files, []string{"a", "b"}) {
		t.Fatal("combined patch lost a step", r.Assistance.Patch)
	}
	checkCombinedPatch(t, f, probe)
}
func TestAssistPatchConcurrentConflictHeld(t *testing.T) {
	f := newPatchFixture(t)
	a, ra := f.hold(t, "a", f.base, nil)
	b, rb := f.hold(t, "b", f.base, nil)
	for root, v := range map[string]string{ra: "first fix\n", rb: "second fix\n"} {
		if err := os.WriteFile(filepath.Join(root, "a"), []byte(v), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.fold(t, a); err != nil {
		t.Fatal(err)
	}
	owner := f.pods.owners["b"]
	owner.mu.Lock()
	owner.runtime.quiesce = func(context.Context) error {
		t.Error("known conflict reached process scan")
		return holdProcessFailure("hold scan unavailable; retry resume", "forced procfs read failure")
	}
	owner.mu.Unlock()
	if err := f.fold(t, b); err == nil || !strings.Contains(err.Error(), "patch conflicts with earlier fix") {
		t.Fatal("first resume hid the sibling conflict", err)
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.closed || owner.closing || owner.rerun != nil || owner.captured {
		t.Fatal("conflict released or froze second hold")
	}
}
func TestAssistSiblingReleaseOrderFolds(t *testing.T) {
	f := newPatchFixture(t)
	a, ra := f.hold(t, "a", f.base, nil)
	b, rb := f.hold(t, "b", f.base, nil)
	if err := os.WriteFile(filepath.Join(ra, "a"), []byte("fix a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rb, "b"), []byte("fix b\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, b); err != nil {
		t.Fatal("later cycle could not release first", err)
	}
	if err := f.fold(t, a); err != nil {
		t.Fatal("earlier cycle could not release second", err)
	}
	r, err := f.runs.Run(t.Context(), a.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Assistance.Patch.Version != 1 || !reflect.DeepEqual(r.Assistance.Patch.Files, []string{"a", "b"}) {
		t.Fatal("release order lost combined chain head", r.Assistance.Patch)
	}
}
func TestAssistHelperRehydratePrivateManifest(t *testing.T) {
	f := newPatchFixture(t)
	a, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("fix a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, a); err != nil {
		t.Fatal(err)
	}
	archive, m := f.deliver(t, "b")
	b, root := f.hold(t, "b", archive, m)
	var rec assistpatch.Recovery
	if err := f.e.patchRPC(t.Context(), b, "rehydrate", &rec); err != nil {
		t.Fatal(err)
	}
	if string(rec.Files["a"].Data) != "fix a\n" {
		t.Fatal("rehydration lost delivered fix", rec)
	}
	if _, err := os.Stat(filepath.Join(root, assistpatch.ManifestFile)); !os.IsNotExist(err) {
		t.Fatal("manifest reached source root", err)
	}
	owner := f.pods.owners["b"]
	owner.mu.Lock()
	original := owner.snapshot["a"]
	owner.snapshot["a"] = assistpatch.Stamp{Digest: sourcecontract.Digest([]byte("prehold write")), Size: 13}
	owner.mu.Unlock()
	if err := f.e.patchRPC(t.Context(), b, "rehydrate", &rec); err == nil {
		t.Fatal("pre-hold overwrite rehydrated after being reverted")
	}
	owner.mu.Lock()
	owner.snapshot["a"] = original
	owner.mu.Unlock()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("tampered"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.e.patchRPC(t.Context(), b, "rehydrate", &rec); err == nil {
		t.Fatal("unverified workspace rehydrated")
	}
}

func TestAssistPatchBlockedCanBeCorrected(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.MkdirAll(filepath.Join(root, ".oberth"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".oberth", "build.yaml"), []byte("refused edit"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err == nil {
		t.Fatal("configuration released")
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || r.Assistance.Cycles[0].Patch.State != "blocked" || r.Assistance.Cycles[0].Cause != "patch_blocked" {
		t.Fatal("blocked collection lacks fixed checkpoint", err, r.Assistance)
	}
	if err = os.Remove(filepath.Join(root, ".oberth", "build.yaml")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "a"), []byte("reviewable fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err = f.fold(t, h); err != nil {
		t.Fatal("corrected hold stayed blocked", err)
	}
}

func TestAssistPatchCaptureFreezesExec(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("fix"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	o := f.pods.owners["a"]
	child, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"true"}})
	if child != nil || frame.Type != "closed" {
		t.Fatal("sealed source changed before dispatch", frame)
	}
	_, frame, _, _ = o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "resume", Op: "rerun"})
	if frame.Type != "rerunning" {
		t.Fatal("sealed source cannot explicitly rerun", frame)
	}
	if len(o.manifest.Files) != 0 || o.delivered["a"].Digest != sourcecontract.Digest([]byte("fix")) {
		t.Fatal("accepted edits changed delivered version or were forgotten")
	}
}
func TestAssistHoldEntrySnapshotStable(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	r := f.pods.runtimes["a"]
	for _, v := range []string{"first", "second"} {
		var out, diagnostic bytes.Buffer
		code := r.client(t.Context(), append(holdOperation(h, "exec", v)[1:], "--", "sh", "-c", `printf '%s' "$1" > "$2"`, "sh", v, filepath.Join(root, "a")), HoldIO{Out: &out, Err: &diagnostic})
		if code != 0 {
			t.Fatal(code, diagnostic.String())
		}
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	err := f.e.patches.With(t.Context(), h.RunID, func(s *assistpatch.State, _ bool) error {
		if string(s.Overlay["a"].Data) != "second" {
			t.Fatal("exec moved entry snapshot", s.Overlay)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
func TestAssistPatchCaptureRequiresServerPeer(t *testing.T) {
	o, path, _ := testHoldOwner(t)
	o.runtime.rerunPeer = func(net.Conn) bool { return false }
	for _, op := range []string{"apply", "capture", "capture-result", "unseal", "revert", "rehydrate", "preview"} {
		_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "patch", Op: op})
		if frame := next(); frame.Type != "refused" || frame.Reason != "rerun requires server exec" {
			t.Fatal("inspection reached patch control", op, frame)
		}
	}
}
func TestAssistPatchSourceArming(t *testing.T) {
	tmpl := &wf.Template{Container: &core.Container{Command: []string{"false"}, WorkingDir: "/work/src"}, Inputs: wf.Inputs{Artifacts: []wf.Artifact{{Name: "source", Path: "/work/src", Mode: new(int32(0755)), ArtifactLocation: wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: "oberth", Key: argoworkflow.SourceArtifactKey, Configuration: `{"version":1,"kind":"main"}`}}}}}, Outputs: wf.Outputs{Parameters: []wf.Parameter{{Name: "result", ValueFrom: &wf.ValueFrom{Path: "result"}}}}}
	if err := wrapHold(t.Context(), nativeLeaf{template: tmpl, issued: map[string]string{argoworkflow.SourceArtifactKey: "issued-run"}}, nativebinding.Preparation{HelperImage: "image"}); err != nil {
		t.Fatal(err)
	}
	pod, err := argoutil.ApplyPodSpecPatch(core.PodSpec{InitContainers: []core.Container{{Name: "init-artifact-oberth"}}}, tmpl.PodSpecPatch)
	if err != nil {
		t.Fatal(err)
	}
	wantMounts := []core.VolumeMount{{Name: "oberth-hold-state", MountPath: holdState}, {Name: "oberth-hold-timing", MountPath: sourcecontract.HoldTimingDirectory}}
	if !reflect.DeepEqual(pod.InitContainers[0].VolumeMounts, wantMounts) {
		t.Fatal("manifest is not outside the source root", pod.InitContainers)
	}
	values := armedEnvironment(tmpl.Container)
	if values["OBERTH_HOLD_SOURCE"].Value != "1" || values["OBERTH_HOLD_EXCLUDES"].Value != `["result"]` {
		t.Fatal("source snapshot or declared output exclusion absent", values)
	}
	tmpl.Outputs.Parameters[0].ValueFrom.Path = "{{inputs.parameters.path}}"
	if argoworkflow.HoldOutputExcludes(tmpl, tmpl.Container) != "unresolved" {
		t.Fatal("dynamic output path exported")
	}
}

func TestAssistPatchUsesCIgnoreRules(t *testing.T) {
	f := newPatchFixture(t)
	f.base = patchArchive(t, map[string]string{"a": "C a\n", "b": "C b\n", ".gitignore": "cache/\n"})
	archive, m := f.deliver(t, "a")
	h, root := f.hold(t, "a", archive, m)
	if err := os.Mkdir(filepath.Join(root, "cache"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cache", "blob"), []byte{0}, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("changed ignore rules expanded collection", err)
	}
}
func TestAssistOverlayScopes(t *testing.T) {
	f := newPatchFixture(t)
	f.runs.Before = func(string, bool) error { return fmt.Errorf("ordinary source must not read assist state") }
	for _, d := range []AssistDelivery{{RunID: "patch-run"}, {RunID: "patch-run", AssistRequested: true}} {
		b := f.b
		if d.AssistRequested {
			b.Descriptor.Kind = sourcecontract.Pinned
		}
		body := io.NopCloser(strings.NewReader("plain"))
		stage, err := f.e.AssistStage(t.Context(), d, b, body)
		if err != nil || len(stage.Manifest) != 0 || stage.Body != body {
			t.Fatal("ordinary or pinned source entered overlay path", stage, err)
		}
		_ = body.Close()
	}
}

type patchCollectionWorkflow struct{ Workflows }

func (patchCollectionWorkflow) Patch(context.Context, PatchRequest) (*wf.Workflow, error) {
	return &wf.Workflow{}, nil
}
func TestAssistPatchCollectionDropsMemory(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("fix"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	f.e.config.Workflows = patchCollectionWorkflow{}
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "workflow"}}
	if err := f.e.settleArchive(t.Context(), &tracking{binding: f.binding}, w); err != nil {
		t.Fatal(err)
	}
	if err := f.e.patches.With(t.Context(), h.RunID, func(_ *assistpatch.State, present bool) error {
		if present {
			t.Fatal("run collection retained overlay memory")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAssistPatchNativeLossDropsMemory(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("fix"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	f.e.observationSucceeded(t.Context(), &tracking{binding: f.binding, lost: true})
	if err := f.e.patches.With(t.Context(), h.RunID, func(_ *assistpatch.State, present bool) error {
		if present {
			t.Fatal("native loss retained overlay memory")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
