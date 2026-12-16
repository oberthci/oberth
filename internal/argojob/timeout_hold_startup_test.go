package argojob_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Reconcile admitted workflows through the pinned production controller. The
// Pod includes the bounded hold window while init runs and main has not started.
func TestTimeoutHoldNativeStartupDeadline(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"container", "script", "inherited", "init"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			checkTimeoutHoldNativeStartup(t, kind)
		})
	}
}

func checkTimeoutHoldNativeStartup(t *testing.T, kind string) {
	t.Helper()
	w := deadlineHoldWorkflow(kind, 60)
	if kind == "init" {
		w.Spec.Templates[0].InitContainers = []wf.UserContainer{{Container: core.Container{Name: "prepare", Image: "example.test/build:1", Command: []string{"sh", "-c", "read line"}}}}
	}
	pod := renderTimeoutHoldPod(t, w)
	checkNativeTimeoutResume(t, pod)
	if len(pod.Spec.InitContainers) == 0 || len(pod.Status.ContainerStatuses) != 0 {
		t.Fatal("fixture did not observe pre-main startup", pod.Status)
	}
	if pod.Spec.ActiveDeadlineSeconds == nil || *pod.Spec.ActiveDeadlineSeconds != 1560 {
		t.Error("Pod lost bounded startup/hold lifetime", pod.Spec.ActiveDeadlineSeconds)
	}
}

func renderTimeoutHoldPod(t *testing.T, w *wf.Workflow) *core.Pod {
	t.Helper()
	return renderPreparedTimeoutPod(t, prepareDeadlineHold(t, w).View())
}
func renderPreparedTimeoutPod(t *testing.T, prepared admissioncontract.PreparedView) *core.Pod {
	t.Helper()
	if !prepared.Plan.Entries[0].HoldArmed {
		t.Fatal("startup fixture did not arm")
	}
	directory := t.TempDir()
	raw, err := json.Marshal(prepared.Workflow)
	compositionOK(t, err)
	compositionOK(t, os.WriteFile(filepath.Join(directory, "default.json"), raw, 0600))
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthPodEvidencePods$/^default$")
	command.Env = append(os.Environ(), "OBERTH_POD_EVIDENCE_CASES="+directory)
	if raw, err := controllertest.Output(command); err != nil {
		t.Fatalf("native startup Pod: %v\n%s", err, raw)
	}
	var pods core.PodList
	readNativeJSON(t, filepath.Join(directory, "default.pods.json"), &pods)
	if len(pods.Items) != 1 {
		t.Fatal("missing startup Pod", pods)
	}
	if got := holdCommandDeadline(prepared.Workflow.Spec.Templates[0]); got != "60" {
		t.Fatal("native extension changed command budget", got)
	}
	return &pods.Items[0]
}

func TestTimeoutHoldNativeOuterDeadline(t *testing.T) {
	for _, kind := range []string{"workflow", "timeout"} {
		t.Run(kind, func(t *testing.T) {
			w := deadlineHoldWorkflow("container", 60)
			if kind == "workflow" {
				w.Spec.ActiveDeadlineSeconds = new(int64(30))
			} else {
				w.Spec.Templates[0].Timeout = "30s"
			}
			pod := renderTimeoutHoldPod(t, w)
			if pod.Spec.ActiveDeadlineSeconds == nil || *pod.Spec.ActiveDeadlineSeconds <= 0 || *pod.Spec.ActiveDeadlineSeconds > 30 {
				t.Fatal("outer deadline extended", pod.Spec.ActiveDeadlineSeconds)
			}
		})
	}
}

// Keep Pod/node identities and the real list/resume adapter. Supply the actual
// ADS created by admission plus the pinned controller, after one second startup
// and the full command budget. Only an explicit patch/resume may dispatch work.
func checkNativeTimeoutResume(t *testing.T, pod *core.Pod) {
	t.Helper()
	f, _ := patchNative(t)
	f.pods.Object.Spec.ActiveDeadlineSeconds = pod.Spec.ActiveDeadlineSeconds
	f.pods.Object.Status.StartTime = new(meta.NewTime(compositionClock().Add(-61 * time.Second)))
	transport := &submittedPatchTransport{f: f}
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		var status bytes.Buffer
		copy := q
		copy.Err = &status
		err := transport.exec(ctx, copy)
		_, writeErr := fmt.Fprint(q.Err, strings.Replace(status.String(), `"t":`, `"reason":"patch-only hold","t":`, 1))
		if err != nil {
			return err
		}
		return writeErr
	}
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	raw, err := json.Marshal(rows)
	compositionOK(t, err)
	t.Logf("native Pod ADS=%d; startup=1s; command budget=60s; holds=%s", *pod.Spec.ActiveDeadlineSeconds, raw)
	f.request.Patch = "diff --git a/review.txt b/review.txt\nnew file mode 100644\n--- /dev/null\n+++ b/review.txt\n@@ -0,0 +1 @@\n+submitted fix\n"
	if err := e.HoldResume(t.Context(), f.request); err != nil {
		t.Errorf("native ADS timeout has no usable patch-only hold: %v; applied=%v dispatches=%d", err, transport.applied, f.dispatches)
		return
	}
	if !transport.applied || f.dispatches != 1 {
		t.Error("source patch did not dispatch explicit resume")
	}
	t.Logf("explicit patch applied=%v dispatches=%d", transport.applied, f.dispatches)
}

func TestTimeoutHoldTimingIsolation(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"container", "script", "inherited", "source", "output-plugin", "archive-plugin", "archive-fallback", "archive-incomplete-plugin", "archive-logs", "archive-override-plugin"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			checkTimingIsolation(t, kind)
		})
	}
}
func checkTimingIsolation(t *testing.T, kind string) {
	t.Helper()
	w := timingIsolationWorkflow(kind)
	prepared := preparePodEvidenceWorkflow(t, "explicit", w).View()
	admitted := prepared.Workflow.Spec.Templates[0]
	for _, c := range []core.Container{*holdTestMain(admitted), admitted.InitContainers[1].Container, admitted.InitContainers[2].Container, admitted.Sidecars[1].Container, admitted.Sidecars[2].Container} {
		assertTimingInput(t, c, "/oberth-hold-timing")
	}
	pod := renderPreparedTimeoutPod(t, prepared)
	captureHoldPluginPod(t, "isolation-"+kind, pod)
	checkTimingIsolationPod(t, pod)
	if strings.HasSuffix(kind, "-plugin") {
		assertTimingPlugin(t, pod)
	}
}
func timingIsolationWorkflow(kind string) *wf.Workflow {
	shape := kind
	if strings.HasPrefix(kind, "archive-") || strings.HasSuffix(kind, "-plugin") {
		shape = "source"
	}
	w := deadlineHoldWorkflow(shape, 60)
	leaf := &w.Spec.Templates[0]
	if shape == "source" {
		leaf.Inputs.Artifacts = []wf.Artifact{{Name: "source", Path: "/work/src", Mode: new(int32(0755)), ArtifactLocation: wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: "oberth", Key: "{{workflow.parameters.oberth-source}}", Configuration: `{"version":1,"kind":"main"}`}}}}
	}
	configureTimingPluginFixture(w, kind)
	main := holdTestMain(*leaf)
	main.Lifecycle = &core.Lifecycle{PostStart: &core.LifecycleHandler{Exec: &core.ExecAction{Command: []string{"true"}}}}
	leaf.InitContainers = []wf.UserContainer{
		{Container: core.Container{Name: "prepare", Image: "example.test/build:1", Command: []string{"true"}}, MirrorVolumeMounts: new(true)},
		{Container: core.Container{Name: "prepare-plain", Image: "example.test/build:1", Command: []string{"true"}}, MirrorVolumeMounts: new(false)},
		{Container: core.Container{Name: "prepare-default", Image: "example.test/build:1", Command: []string{"true"}}},
	}
	leaf.Sidecars = []wf.UserContainer{
		{Container: core.Container{Name: "watch", Image: "example.test/build:1", Command: []string{"sleep", "3600"}, Lifecycle: &core.Lifecycle{PostStart: &core.LifecycleHandler{Exec: &core.ExecAction{Command: []string{"true"}}}}}, MirrorVolumeMounts: new(true)},
		{Container: core.Container{Name: "watch-plain", Image: "example.test/build:1", Command: []string{"sleep", "3600"}}, MirrorVolumeMounts: new(false)},
		{Container: core.Container{Name: "watch-default", Image: "example.test/build:1", Command: []string{"sleep", "3600"}}},
	}
	return w
}
func checkTimingIsolationPod(t *testing.T, pod *core.Pod) {
	t.Helper()
	found := map[string]bool{}
	producers := 0
	for _, c := range append(pod.Spec.Containers, pod.Spec.InitContainers...) {
		assertTimingMounts(t, c)
		switch c.Name {
		case "main", "prepare", "watch", "prepare-plain", "watch-plain", "prepare-default", "watch-default":
			assertTimingInput(t, c, "/oberth-hold-timing")
			found[c.Name] = true
			if (c.Name == "main" || c.Name == "watch") && (c.Lifecycle == nil || c.Lifecycle.PostStart == nil) {
				t.Fatal("authored hook removed")
			}
		case "wait":
			assertTimingInput(t, c, "/mainctrfs/oberth-hold-timing")
			found[c.Name] = true
		case "oberth-pod-evidence", "init-artifact-oberth":
			assertTimingProducer(t, c)
			producers++
		}
	}
	if len(found) != 8 || producers != 1 {
		t.Fatal("missing authored containers or authenticated producer", found, producers)
	}
}
func assertTimingMounts(t *testing.T, c core.Container) {
	t.Helper()
	if c.Image == "" {
		t.Errorf("native container lacks image: %s", c.Name)
	}
	paths := map[string]bool{}
	for _, m := range c.VolumeMounts {
		if paths[m.MountPath] {
			t.Errorf("duplicate mount path in %s: %s", c.Name, m.MountPath)
		}
		paths[m.MountPath] = true
		if m.Name == "oberth-hold-timing" && !m.ReadOnly && c.Name != "oberth-pod-evidence" && c.Name != "init-artifact-oberth" {
			t.Errorf("non-producer can write native timing: %s %+v", c.Name, m)
		}
	}
}

func assertTimingProducer(t *testing.T, c core.Container) {
	t.Helper()
	for _, m := range c.VolumeMounts {
		if m.Name == "oberth-hold-timing" && m.MountPath == "/oberth-hold-timing" && !m.ReadOnly {
			return
		}
	}
	t.Fatalf("authenticated producer lacks timing output: %s", c.Name)
}
func holdTestMain(t wf.Template) *core.Container {
	if t.Container != nil {
		return t.Container
	}
	return &t.Script.Container
}
func assertTimingInput(t *testing.T, c core.Container, path string) {
	t.Helper()
	found := 0
	for _, m := range c.VolumeMounts {
		if m.Name != "oberth-hold-timing" {
			continue
		}
		if !m.ReadOnly || m.MountPath != path {
			t.Fatalf("authored container can write native timing: %s %+v", c.Name, m)
		}
		found++
	}
	if found != 1 {
		t.Errorf("authored container needs exactly one isolated timing input: %s got %d", c.Name, found)
	}
}

func assertTimingPlugin(t *testing.T, pod *core.Pod) {
	t.Helper()
	for _, c := range pod.Spec.Containers {
		if c.Name == "artifact-plugin-oberth" {
			assertTimingInput(t, c, "/mainctrfs/oberth-hold-timing")
			return
		}
	}
	t.Fatal("missing native output plugin sidecar")
}

func configureTimingPluginFixture(w *wf.Workflow, kind string) {
	if !strings.HasPrefix(kind, "archive-") && kind != "output-plugin" {
		return
	}
	leaf := &w.Spec.Templates[0]
	leaf.Outputs.Artifacts = []wf.Artifact{{Name: "result", Path: "/tmp/result"}, {Name: "other", Path: "/tmp/other"}}
	location := wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: "oberth", Key: "result", Configuration: "{}"}}
	if kind == "output-plugin" {
		for i := range leaf.Outputs.Artifacts {
			leaf.Outputs.Artifacts[i].ArtifactLocation = location
		}
		return
	}
	leaf.ArchiveLocation = &location
	if kind == "archive-plugin" {
		return
	}
	location.Plugin.Configuration = ""
	if kind == "archive-fallback" {
		return
	}
	for i := range leaf.Outputs.Artifacts {
		leaf.Outputs.Artifacts[i].Raw = &wf.RawArtifact{Data: "result"}
	}
	if kind == "archive-logs" || kind == "archive-override-plugin" {
		w.Spec.ArchiveLogs = new(true)
	}
	if kind == "archive-override-plugin" {
		location.ArchiveLogs = new(false)
	}
}
