package argojob_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
)

func authoredCommonShapeWorkflow(t *testing.T, shape string) *wf.Workflow {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "common-shapes", shape+".yaml"))
	compositionOK(t, err)
	w, err := argoworkflow.Decode(raw)
	compositionOK(t, err)
	return w
}

// Runtime shape tests use literal object keys. Authored workflow tags are
// separately pinned to admission refusal, without weakening cycle assertions.
func commonShapeWorkflow(t *testing.T, shape string) *wf.Workflow {
	t.Helper()
	w := authoredCommonShapeWorkflow(t, shape)
	for i := range w.Spec.Templates {
		for j := range w.Spec.Templates[i].Outputs.Artifacts {
			artifact := &w.Spec.Templates[i].Outputs.Artifacts[j]
			if artifact.S3 != nil {
				artifact.S3.Key = strings.ReplaceAll(artifact.S3.Key, "{{workflow.uid}}", "literal-shapes")
			}
		}
	}
	return w
}

func TestCommonShapeLocationExpressionsRefuse(t *testing.T) {
	for _, shape := range []string{"sidecar", "container-build", "artifact-chain", "retry"} {
		t.Run(shape, func(t *testing.T) {
			w := authoredCommonShapeWorkflow(t, shape)
			_, err := tryPreparePodEvidenceWorkflow(t, "explicit", w)
			assertLocationRefusal(t, err, "install", "outputs.deps", "s3.key")
		})
	}
}

func TestCommonShapesNative(t *testing.T) {
	// Run beneath an armed outer step, as the branch pipeline does.
	t.Setenv("OBERTH_HOLD_SOURCE", "1")
	t.Setenv("OBERTH_HOLD_INPUTS", "[]")
	t.Setenv("OBERTH_HOLD_PATCH_ONLY", "1")
	t.Setenv("OBERTH_SECRETSTORE_CONFIG", "/outer-step/config")
	directory := t.TempDir()
	config, err := os.ReadFile(filepath.Join("testdata", "common-shapes", "executor-config.yaml"))
	compositionOK(t, err)
	compositionOK(t, os.WriteFile(filepath.Join(directory, "executor-config.yaml"), config, 0600))
	views := map[string]admissioncontract.PreparedView{}
	for _, shape := range []string{"sidecar", "container-build", "artifact-chain", "retry"} {
		authored := commonShapeWorkflow(t, shape)
		// Keep the service oracle independent; only the timing input is added.
		service := authored.GetTemplateByName("build").DeepCopy().Sidecars
		for i := range service {
			service[i].VolumeMounts = append(service[i].VolumeMounts, core.VolumeMount{Name: "oberth-hold-timing", MountPath: "/oberth-hold-timing", ReadOnly: true})
		}
		raw, err := json.Marshal(service)
		compositionOK(t, err)
		compositionOK(t, os.WriteFile(filepath.Join(directory, shape+"-service.json"), raw, 0600))
		view := prepareExplicitCommands(t, authored)
		preparedService, err := json.Marshal(view.Workflow.GetTemplateByName("build").Sidecars)
		compositionOK(t, err)
		if string(preparedService) != string(raw) {
			t.Fatalf("%s: service sidecar changed during preparation", shape)
		}
		if len(view.Plan.Entries) != 3 {
			t.Fatal(view.Plan)
		}
		for _, e := range view.Plan.Entries {
			if !e.HoldEligible || !e.HoldArmed || e.HoldRefusal != "" {
				t.Fatalf("%s: %+v", shape, e)
			}
		}
		views[shape] = view
		raw, err = json.Marshal(view.Workflow)
		compositionOK(t, err)
		compositionOK(t, os.WriteFile(filepath.Join(directory, shape+".json"), raw, 0600))
	}
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthCommonShapes$", "-test.v")
	command.Env = append(command.Env, "OBERTH_SHAPES_CASES="+directory, "OBERTH_FINAL_RETRY_HELPER="+os.Args[0])
	raw, err := controllertest.Output(command)
	if err != nil {
		t.Fatalf("native common shapes: %v\n%s", err, raw)
	}
	t.Log(string(raw))
	for shape, view := range views {
		t.Run(shape+"/cycle", func(t *testing.T) { checkCommonShapeCycle(t, directory, shape, view) })
	}
}

func checkCommonShapeCycle(t *testing.T, directory, shape string, view admissioncontract.PreparedView) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(directory, shape+"-result.json"))
	compositionOK(t, err)
	var got struct {
		Workflow *wf.Workflow
		Receipt  struct {
			PodUID     string            `json:"pod_uid"`
			Generation int64             `json:"generation"`
			Outcome    string            `json:"outcome"`
			Result     *model.HoldResult `json:"result"`
		}
	}
	compositionOK(t, json.Unmarshal(raw, &got))
	receipt := got.Receipt
	if receipt.PodUID != "uid" || receipt.Generation != 1 || receipt.Outcome != "passed" {
		t.Fatalf("wrong helper receipt: %+v", receipt)
	}
	checkCommonShapeResult(t, receipt.Result)
	observation := commonShapeProjection(t, got.Workflow, view.Plan, shape)
	nodeID := successfulShapeNode(t, got.Workflow)
	// Replay actual helper completion through the existing cycle owner; exec and
	// resume must belong to one intervention in the native hold generation.
	owner := statefake.NewRuns(compositionClock)
	r := stateport.Run{Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}, WorkflowUID: string(got.Workflow.UID)}, Admission: view}
	r.ID, r.Status = shape, stepmodel.RunRunning
	owner.SeedRun(r)
	for _, op := range []string{"exec", "reserve", "resume", "finish"} {
		r, err = owner.Run(t.Context(), shape)
		compositionOK(t, err)
		q := stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: "build", NodeID: nodeID, PodUID: receipt.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: op, NativeUID: r.Origin.NativeUID(), Generation: receipt.Generation}}
		if op == "exec" {
			q.Argv, q.TimeoutS = []string{"repair"}, 10
		}
		if op == "finish" {
			q.Cycle.Outcome, q.Cycle.Exit = receipt.Result.Outcome, new(receipt.Result.ExitCode)
		}
		if err := owner.Assist(t.Context(), stateport.Action{Actor: "fixer"}, q); err != nil {
			t.Fatalf("cycle %s: %v", op, err)
		}
	}
	r, err = owner.Run(t.Context(), shape)
	compositionOK(t, err)
	compositionOK(t, owner.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: observation.Status}))
	r, err = owner.Run(t.Context(), shape)
	compositionOK(t, err)
	if r.Status != stepmodel.RunPassed || r.Assistance.Count != 1 || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Outcome != "passed" {
		t.Fatal("shape did not end as one cycle", r.Assistance)
	}
}

func TestCommonShapesPreciseArming(t *testing.T) {
	for _, shape := range []string{"sidecar", "container-build", "artifact-chain", "retry"} {
		t.Run(shape, func(t *testing.T) {
			w := commonShapeWorkflow(t, shape)
			leaf := w.GetTemplateByName("build")
			reason := ""
			switch shape {
			case "sidecar":
				leaf.Sidecars[0].Env = []core.EnvVar{{Name: "TOKEN", ValueFrom: &core.EnvVarSource{SecretKeyRef: &core.SecretKeySelector{LocalObjectReference: core.LocalObjectReference{Name: "private"}, Key: "key"}}}}
				reason = "reads a secret"
			case "container-build":
				leaf.Container.Command = nil
				reason = "no explicit command"
			case "artifact-chain":
				leaf.Inputs.Artifacts[0].Optional = true
				reason = "input deps: optional mount"
			case "retry":
				leaf.RetryStrategy.RetryPolicy = wf.RetryPolicyOnTransientError
				reason = "retries on failure"
			}
			document, err := json.Marshal(w)
			compositionOK(t, err)
			request := armingRequest(t, document)
			request.Grants = []admissioncontract.GrantEvidence{{Repository: request.Repository, File: request.SelectedFile, Step: "build", Kind: "cluster-secret", Path: "private", Revision: "approved", State: admissioncontract.StateVerified}}
			view := prepareArmingRequest(t, request, argoworkflow.Policy{}).View()
			if shape == "sidecar" {
				checkCommonShapePatchOnly(t, view, reason)
				return
			}
			checkCommonShapeRefusal(t, view, reason)
		})
	}
}

func TestCommonShapesMutableInputVolumeRefused(t *testing.T) {
	for _, shape := range []string{"sidecar", "container-build", "artifact-chain", "retry"} {
		t.Run(shape, func(t *testing.T) {
			w := commonShapeWorkflow(t, shape)
			w.GetTemplateByName("build").Inputs.Artifacts[0].Path = "/work/deps"
			view := prepareExplicitCommands(t, w)
			checkCommonShapeRefusal(t, view, "input deps: mutable volume")
		})
	}
}

func checkCommonShapeResult(t *testing.T, result *model.HoldResult) {
	t.Helper()
	if result == nil || result.Outcome != "passed" || result.ExitCode != 0 || result.OperationID != "cycle-1" {
		t.Fatal("wrong helper result", result)
	}
}

func commonShapeProjection(t *testing.T, w *wf.Workflow, plan admissioncontract.Plan, shape string) argojob.Observation {
	t.Helper()
	observation, err := argojob.Project(t.Context(), argojob.Projection{Plan: plan, Workflow: w})
	compositionOK(t, err)
	if observation.Status != stepmodel.RunPassed || len(observation.Steps) != 3 {
		t.Fatalf("native run did not pass: %+v", observation)
	}
	for _, s := range observation.Steps {
		want := 1
		if shape == "retry" && s.Path == "build" {
			want = 3
		}
		if s.Status != stepmodel.StepPassed || s.AttemptCount != want {
			t.Fatal("downstream or retry projection", s)
		}
	}
	return observation
}

func successfulShapeNode(t *testing.T, w *wf.Workflow) string {
	t.Helper()
	for id, n := range w.Status.Nodes {
		if n.Type == wf.NodeTypePod && n.TemplateName == "build" && n.Phase == wf.NodeSucceeded {
			return id
		}
	}
	t.Fatal("successful held native node missing")
	return ""
}

func checkCommonShapeRefusal(t *testing.T, view admissioncontract.PreparedView, reason string) {
	t.Helper()
	i := slices.IndexFunc(view.Plan.Entries, func(e admissioncontract.PlanEntry) bool { return e.Name == "build" })
	if i < 0 {
		t.Fatal(view.Plan)
	}
	entry := view.Plan.Entries[i]
	if entry.HoldArmed || entry.HoldEligible || string(entry.HoldRefusal) != reason || entry.UnarmedReason() != "not armed: "+reason || len(entry.UnarmedReason()) > 40 || slices.Contains(view.Workflow.GetTemplateByName("build").Container.Command, "/oberth-hold/bin/oberth-hold") {
		t.Fatalf("%+v want %q", entry, reason)
	}
}

func checkCommonShapePatchOnly(t *testing.T, view admissioncontract.PreparedView, reason string) {
	t.Helper()
	i := slices.IndexFunc(view.Plan.Entries, func(e admissioncontract.PlanEntry) bool { return e.Name == "build" })
	if i < 0 {
		t.Fatal(view.Plan)
	}
	entry := view.Plan.Entries[i]
	if !entry.HoldArmed || !entry.HoldEligible || entry.HoldRefusal != "" || string(entry.HoldPatchOnly) != reason {
		t.Fatal("secret sidecar did not arm patch-only", entry)
	}
	main := view.Workflow.GetTemplateByName("build").Container
	if !slices.Contains(main.Command, "/oberth-hold/bin/oberth-hold") || !slices.ContainsFunc(main.Env, func(v core.EnvVar) bool { return v.Name == "OBERTH_HOLD_PATCH_ONLY" && v.Value == "1" }) {
		t.Fatal("secret sidecar lost restricted native helper")
	}
}
