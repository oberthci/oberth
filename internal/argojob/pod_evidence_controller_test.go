package argojob_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/workflow/common"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
	psapolicy "k8s.io/pod-security-admission/policy"
)

func TestPodEvidenceNativeCreationAndRestrictedPolicy(t *testing.T) {
	directory := t.TempDir()
	for _, kind := range []string{"unarmed", "default", "explicit", "mixed", "source", "artifacts"} {
		w := podEvidenceAdmission(t, kind).View().Workflow
		raw, err := json.Marshal(w)
		compositionOK(t, err)
		compositionOK(t, os.WriteFile(filepath.Join(directory, kind+".json"), raw, 0600))
	}
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthPodEvidencePods$")
	command.Env = append(os.Environ(), "OBERTH_POD_EVIDENCE_CASES="+directory)
	if raw, err := controllertest.Output(command); err != nil {
		t.Fatalf("pinned native controller: %v\n%s", err, raw)
	}
	evaluator, err := psapolicy.NewEvaluator(psapolicy.DefaultChecks(), nil)
	compositionOK(t, err)
	for _, kind := range []string{"unarmed", "default", "explicit", "mixed", "source", "artifacts"} {
		t.Run(kind, func(t *testing.T) { checkPodEvidenceNativeCase(t, directory, kind, evaluator) })
	}
}

func checkPodEvidenceNativeCase(t *testing.T, directory, kind string, evaluator psapolicy.Evaluator) {
	t.Helper()
	var pods core.PodList
	readNativeJSON(t, filepath.Join(directory, kind+".pods.json"), &pods)
	count := 0
	for i := range pods.Items {
		pod := &pods.Items[i]
		if result := restrictedHelperResult(evaluator, pod); !result.Allowed {
			t.Fatal("restricted-v1.35 rejected native Pod", result.ForbiddenDetail())
		}
		checkPodEvidenceStartupHook(t, pod, kind)
		if kind == "artifacts" {
			checkNativeArtifactPod(t, pod)
		}
		for _, init := range pod.Spec.InitContainers {
			if init.Name != "oberth-pod-evidence" {
				continue
			}
			count++
			checkPodEvidenceNativeIdentity(t, pod, init)
			checkPodEvidenceRestrictedControls(t, evaluator, pod)
		}
	}
	want := 1
	if kind == "mixed" {
		want = 2
	}
	if kind == "unarmed" || kind == "source" || kind == "artifacts" {
		want = 0
	}
	if count != want {
		t.Fatal("wrong mandatory registration count", count, want)
	}
}

func checkPodEvidenceStartupHook(t *testing.T, pod *core.Pod, kind string) {
	t.Helper()
	if kind != "default" {
		return
	}
	for _, c := range pod.Spec.Containers {
		if c.Name == "main" && (c.Lifecycle == nil || c.Lifecycle.PostStart == nil) {
			t.Fatal("source-free authored hook removed")
		}
	}
}

func checkPodEvidenceNativeIdentity(t *testing.T, pod *core.Pod, init core.Container) {
	t.Helper()
	mount := core.VolumeMount{Name: "exec-sa-token", MountPath: common.ServiceAccountTokenMountPath, ReadOnly: true}
	if !slices.Contains(init.VolumeMounts, mount) {
		t.Fatal("missing private projected token mount", init.VolumeMounts)
	}
	for _, main := range pod.Spec.Containers {
		if main.Name == "main" && slices.Contains(main.Env, core.EnvVar{Name: "OBERTH_HOLD_PROTOCOL", Value: "3"}) {
			assertTimingInput(t, main, "/oberth-hold-timing")
			checkHoldPodDeadlineState(t, init)
		}
	}
	checkPodEvidenceTokenProjection(t, pod)
	checkPodEvidenceWorkloadIsolation(t, pod)
	if !slices.Equal(init.Command, []string{"oberth", "internal-pod-evidence"}) {
		t.Fatal("registration requires a workload shell", init.Command)
	}
}

func checkPodEvidenceTokenProjection(t *testing.T, pod *core.Pod) {
	t.Helper()
	var volumes []core.Volume
	for _, volume := range pod.Spec.Volumes {
		if volume.Name == "exec-sa-token" {
			volumes = append(volumes, volume)
		}
	}
	if len(volumes) != 1 || volumes[0].Secret != nil || volumes[0].Projected == nil {
		t.Fatal("expected exactly one projected executor token", volumes)
	}
	sources := volumes[0].Projected.Sources
	if len(sources) != 3 {
		t.Fatal("native executor projection changed", sources)
	}
	token := &core.ServiceAccountTokenProjection{Path: "token", ExpirationSeconds: new(int64(3600))}
	if !reflect.DeepEqual(sources[0].ServiceAccountToken, token) {
		t.Fatal("native token binding or lifetime changed", sources[0])
	}
	if sources[1].ConfigMap == nil || sources[1].ConfigMap.Name != "kube-root-ca.crt" || sources[2].DownwardAPI == nil {
		t.Fatal("native executor projection changed", sources)
	}
}

func checkPodEvidenceWorkloadIsolation(t *testing.T, pod *core.Pod) {
	t.Helper()
	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken {
		t.Fatal("workload automount enabled")
	}
	for _, c := range pod.Spec.Containers {
		if c.Name == common.WaitContainerName {
			continue
		}
		if slices.ContainsFunc(c.VolumeMounts, func(m core.VolumeMount) bool { return m.Name == "exec-sa-token" }) {
			t.Fatal("executor token leaked to workload", c.Name)
		}
	}
}

func checkPodEvidenceRestrictedControls(t *testing.T, evaluator psapolicy.Evaluator, pod *core.Pod) {
	t.Helper()
	for _, field := range []string{"escalation", "capabilities", "seccomp"} {
		control := pod.DeepCopy()
		for i := range control.Spec.InitContainers {
			if control.Spec.InitContainers[i].Name != "oberth-pod-evidence" {
				continue
			}
			security := control.Spec.InitContainers[i].SecurityContext
			switch field {
			case "escalation":
				security.AllowPrivilegeEscalation = nil
			case "capabilities":
				security.Capabilities = nil
			case "seccomp":
				security.SeccompProfile = nil
			}
		}
		result := restrictedHelperResult(evaluator, control)
		if result.Allowed || !strings.Contains(result.ForbiddenDetail(), "oberth-pod-evidence") {
			t.Fatal("restricted policy accepted missing security floor", field, result.ForbiddenDetail())
		}
	}
}

func podEvidenceAdmission(t *testing.T, kind string) *admissioncontract.PreparedAdmission {
	t.Helper()
	w := fixtureWorkflow("container")
	w.Spec.SecurityContext = &core.PodSecurityContext{RunAsNonRoot: new(true)}
	if kind == "default" {
		w.Spec.Templates[0].Container.Lifecycle = &core.Lifecycle{PostStart: &core.LifecycleHandler{Exec: &core.ExecAction{Command: []string{"true"}}}}
	}
	if kind == "mixed" {
		w = wf.MustUnmarshalWorkflow(conditionalWorkflow)
		w.Spec.SecurityContext = &core.PodSecurityContext{RunAsNonRoot: new(true)}
		w.Spec.Templates[0].DAG.Tasks[0].When = ""
		w.Spec.Templates[0].DAG.Tasks[1].When = ""
		w.Spec.Templates[0].DAG.Tasks[1].Template = "other"
		other := *w.Spec.Templates[1].DeepCopy()
		other.Name = "other"
		other.Container.ReadinessProbe = &core.Probe{ProbeHandler: core.ProbeHandler{Exec: &core.ExecAction{Command: []string{"true"}}}}
		w.Spec.Templates = append(w.Spec.Templates, other)
	}
	if kind == "source" || kind == "artifacts" {
		w.Spec.Templates[0].Inputs.Artifacts = []wf.Artifact{{Name: "source", Path: "/work/src", Mode: new(int32(0755)), ArtifactLocation: wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: "oberth", Key: "{{workflow.parameters.oberth-source}}", Configuration: `{"version":1,"kind":"main"}`}}}}
	}
	if kind == "artifacts" {
		leaf := &w.Spec.Templates[0]
		leaf.Inputs.Artifacts = append(leaf.Inputs.Artifacts, wf.Artifact{Name: "data", Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "retained build output"}}})
		leaf.Outputs.Artifacts = []wf.Artifact{{Name: "result", Path: "/tmp/result"}}
	}

	if kind == "source" || kind == "artifacts" {
		return preparePodEvidenceWorkflow(t, "literal-source-fixture/"+kind, w)
	}
	return preparePodEvidenceWorkflow(t, kind, w)
}
func preparePodEvidenceWorkflow(t *testing.T, kind string, w *wf.Workflow) *admissioncontract.PreparedAdmission {
	t.Helper()
	p, err := tryPreparePodEvidenceWorkflow(t, kind, w)
	compositionOK(t, err)
	if kind == "mixed" && (len(p.View().Plan.Entries) != 2 || !p.View().Plan.Entries[0].HoldArmed || p.View().Plan.Entries[1].HoldArmed) {
		t.Fatal("mixed fixture lost armed/unarmed distinction", p.View().Plan)
	}
	return p
}

func tryPreparePodEvidenceWorkflow(t *testing.T, kind string, w *wf.Workflow) (*admissioncontract.PreparedAdmission, error) {
	t.Helper()
	literalSource := strings.HasPrefix(kind, "literal-source-fixture/")
	kind = strings.TrimPrefix(kind, "literal-source-fixture/")
	r := requestForProgress()

	document, err := json.Marshal(w)
	compositionOK(t, err)
	pipeline := account(t, identityname.PipelineCI, "")
	q := admissioncontract.PrepareRequest{Mode: admissioncontract.ModeSubmit, Repository: r.Repo, RunID: "native-pod-evidence", Ref: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: *r.CommitSHA, Trigger: r.Trigger, SelectedFile: ".oberth/build.yaml", FileBlob: strings.Repeat("b", 40), Document: document, SourceReceipt: sourcecontract.Receipt{Version: 1, Revision: sourcecontract.Revision{Repository: r.Repo, Commit: *r.CommitSHA}, ObjectSHA: r.ObjectSHA, File: ".oberth/build.yaml", Blob: strings.Repeat("b", 40), DocumentDigest: sourcecontract.Digest(document)}, IdentityRequest: admissioncontract.IdentityRequest{Namespace: "ci", PipelineAccount: pipeline}}
	e := argojob.New(argojob.Config{Accounts: nativefake.Accounts{Names: map[string]string{pipeline: "pipeline-uid"}}, Pods: &nativefake.Pods{}, SecretStore: runtimeconfig.SecretDelivery{BrokerAddress: "https://source.example", BrokerServerName: "source", BrokerCAPEM: "public-ca"}})
	hooks := e.Hooks(nativebinding.Preparation{Repository: r.Repo, File: q.SelectedFile, Assist: kind != "unarmed", AssistOptional: kind != "explicit", HelperImage: "oberth.ci/helper:1"})
	hooks.BindSource = func(_ context.Context, d sourcecontract.Descriptor) (sourcecontract.Binding, error) {
		return sourcecontract.Binding{Descriptor: d, RepositoryID: 1, Revision: q.SourceReceipt.Revision}, nil
	}
	if literalSource {
		hooks = literalSourceFixture(t, hooks)
	}
	return argoworkflow.Prepare(t.Context(), q, argoworkflow.Policy{}, hooks)
}

// The native volume declaration must be the same projection as the executor
// patch: declaring it must not create another token or change its audience.
func TestPodEvidenceDeclaredTokenMatchesExecutorPatch(t *testing.T) {
	w := podEvidenceAdmission(t, "default").View().Workflow
	var patch core.PodSpec
	compositionOK(t, json.Unmarshal([]byte(w.Spec.PodSpecPatch), &patch))
	for _, volume := range w.Spec.Volumes {
		if volume.Name == "exec-sa-token" {
			if len(patch.Volumes) != 1 || !reflect.DeepEqual(volume, patch.Volumes[0]) {
				t.Fatal("declared token differs from patched executor token", volume, patch.Volumes)
			}
			return
		}
	}
	t.Fatal("projected token is missing from native volume resolution")
}

func checkNativeArtifactPod(t *testing.T, pod *core.Pod) {
	t.Helper()
	var main bool
	for _, c := range pod.Spec.Containers {
		if c.Name == "main" {
			main = true
			checkNativeArtifactMain(t, c)
		}
	}
	if !main {
		t.Fatal("artifact Pod has no main container")
	}

	for _, c := range pod.Spec.InitContainers {
		if c.Name == "init-artifact-oberth" && slices.ContainsFunc(c.Env, func(v core.EnvVar) bool { return v.Name == "OBERTH_ASSIST_STATE" && v.Value == "1" }) {
			return
		}
	}
	t.Fatal("artifact mount patch erased source checkpoint delivery")
}

func checkNativeArtifactMain(t *testing.T, c core.Container) {
	t.Helper()
	if !strings.Contains(strings.Join(append(slices.Clone(c.Command), c.Args...), " "), "oberth-hold") {
		t.Fatal("artifact step lost held command", c.Command, c.Args)
	}
	var source, data bool
	for _, mount := range c.VolumeMounts {
		switch mount.MountPath {
		case "/work/src":
			source = mount.Name == "input-artifacts" && mount.SubPath == "source" && !mount.ReadOnly
		case "/inputs/data":
			data = mount.Name == "input-artifacts" && mount.SubPath == "data" && !mount.ReadOnly
		}
	}
	if !source || !data {
		t.Fatal("native artifact isolation or source editing lost", c.VolumeMounts)
	}
}

func TestHoldPodDeadlineStateMountedInNativeInit(t *testing.T) {
	for _, kind := range []string{"default", "explicit"} {
		t.Run(kind, func(t *testing.T) {
			view := podEvidenceAdmission(t, kind).View()
			template := view.Workflow.Spec.Templates[0]
			for _, init := range template.InitContainers {
				if init.Name != "oberth-pod-evidence" {
					continue
				}
				checkHoldPodDeadlineState(t, init.Container)
				return
			}
			t.Fatal("native identity init missing")
		})
	}
}

func checkHoldPodDeadlineState(t *testing.T, init core.Container) {
	t.Helper()
	wantEnv := core.EnvVar{Name: "OBERTH_ASSIST_STATE", Value: "1"}
	wantMount := core.VolumeMount{Name: "oberth-hold-timing", MountPath: "/oberth-hold-timing"}
	if !slices.Contains(init.Env, wantEnv) || !slices.Contains(init.VolumeMounts, wantMount) {
		t.Fatal("Pod deadline cannot reach helper", init)
	}
}
