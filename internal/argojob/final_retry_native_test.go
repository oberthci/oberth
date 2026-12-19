package argojob_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestFinalRetryNative(t *testing.T) {
	// Serial: t.Setenv changes the outer step environment and each clock mode.
	t.Setenv("OBERTH_HOLD_SOURCE", "1")
	t.Setenv("OBERTH_HOLD_INPUTS", "[]")
	t.Setenv("OBERTH_HOLD_PATCH_ONLY", "1")
	t.Setenv("OBERTH_SECRETSTORE_CONFIG", "/outer-step/config")
	for _, clockMode := range []string{"current", "stale"} {
		for _, outcome := range []string{"passes-on-retry", "holds-on-last"} {
			t.Run(clockMode+"/"+outcome, func(t *testing.T) {
				t.Setenv("OBERTH_FINAL_RETRY_CLOCK", clockMode)
				checkFinalRetryNative(t, outcome)
			})
		}
	}
}

func checkFinalRetryNative(t *testing.T, outcome string) {
	t.Helper()
	directory := t.TempDir()
	for _, policy := range []wf.RetryPolicy{wf.RetryPolicyOnTransientError, wf.RetryPolicyOnFailure, wf.RetryPolicyAlways} {
		w := retryRunWorkflow(t, "helm")
		w.Spec.Templates = w.Spec.Templates[:2]
		w.Spec.Templates[0].DAG.Tasks = w.Spec.Templates[0].DAG.Tasks[:1]
		leaf := &w.Spec.Templates[1]
		leaf.RetryStrategy = &wf.RetryStrategy{Limit: new(intstr.FromInt(1)), RetryPolicy: policy, Backoff: &wf.Backoff{Duration: "1s", Factor: new(intstr.FromInt(2)), Cap: "2s"}}
		leaf.Container.Command = []string{"sh", "-c"}
		leaf.Container.Args = []string{`if [ "$RETRYHOLD_PASS_ON_RETRY" = 1 ] && [ -f "$RETRYHOLD_FIX_ROOT/commands" ]; then touch "$RETRYHOLD_FIX_ROOT/fixed"; fi; printf 'run\n' >> "$RETRYHOLD_FIX_ROOT/commands"; test -f "$RETRYHOLD_FIX_ROOT/fixed" && exit 0; exit 7`}
		if policy == wf.RetryPolicyAlways {
			leaf.Script = &wf.ScriptTemplate{Container: *leaf.Container, Source: leaf.Container.Args[0]}
			leaf.Script.Args = nil
			leaf.Script.Command = []string{"sh"}
			leaf.Container = nil
		}
		view := prepareExplicitCommands(t, w)
		if len(view.Plan.Entries) != 1 || !view.Plan.Entries[0].HoldArmed || view.Plan.Entries[0].HoldRefusal != "" {
			t.Fatal("finite native retry not armed", view.Plan)
		}
		if !reflect.DeepEqual(view.Workflow.GetTemplateByName(leaf.Name).RetryStrategy, leaf.RetryStrategy) {
			t.Fatal("authored native retry strategy changed")
		}
		raw, err := json.Marshal(view.Workflow)
		compositionOK(t, err)
		compositionOK(t, os.WriteFile(filepath.Join(directory, string(policy)+".json"), raw, 0600))
	}
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthFinalRetryHold$", "-test.v")
	command.Env = append(command.Env, "OBERTH_FINAL_RETRY_CASES="+directory, "OBERTH_FINAL_RETRY_HELPER="+os.Args[0], "OBERTH_FINAL_RETRY_CLOCK="+os.Getenv("OBERTH_FINAL_RETRY_CLOCK"), "OBERTH_FINAL_RETRY_OUTCOME="+outcome)
	raw, err := controllertest.Output(command)
	if err != nil {
		t.Fatalf("native final retry: %v\n%s", err, raw)
	}
	t.Log(string(raw))
}

func TestFinalRetryRefusalStats(t *testing.T) {
	w := retryRunWorkflow(t, "helm")
	w.Spec.Templates[0].RetryStrategy = &wf.RetryStrategy{Limit: new(intstr.FromInt(1)), RetryPolicy: wf.RetryPolicyOnTransientError}
	view := prepareExplicitCommands(t, w)
	entry := view.Plan.Entries[0]
	if entry.HoldArmed || entry.HoldEligible || entry.UnarmedReason() != "not armed: inside replayable group" {
		t.Fatal(entry)
	}
	f := stateport.AssistStatsRun{Run: stateport.Run{RunSummary: stepmodel.RunSummary{ID: "retry", Status: stepmodel.RunFailed}, Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}}}
	f.Run.Admission.Plan.Entries = view.Plan.Entries[:1]
	f.Run.Steps = []stepmodel.RunStep{{Path: entry.Path, Status: stepmodel.StepFailed}}
	counts := assistStatsCounts(t, f)
	want := []model.AssistReasonCount{{Reason: "not armed: inside replayable group", Count: 1}}
	if counts.HoldsNotOffered != 1 || !reflect.DeepEqual(counts.NotOfferedReasons, want) || len(counts.Refusals) != 0 || counts.HoldsOffered != 0 {
		t.Fatal("production refusal bucket changed", counts)
	}
}

func TestFinalRetryHistoricalStatsBucket(t *testing.T) {
	f := stateport.AssistStatsRun{Run: stateport.Run{RunSummary: stepmodel.RunSummary{ID: "historical", Status: stepmodel.RunFailed}, Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}}}
	f.Run.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "build", HoldRefusal: "retries on failure"}}
	f.Run.Steps = []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}}
	counts := assistStatsCounts(t, f)
	want := []model.AssistReasonCount{{Reason: "not armed: retries on failure", Count: 1}}
	if counts.HoldsNotOffered != 1 || !reflect.DeepEqual(counts.NotOfferedReasons, want) || len(counts.Refusals) != 0 {
		t.Fatal("historical production reason bucket changed", counts)
	}
}

// assistStatsCounts aggregates complete in-memory runs with the request accumulator.
func assistStatsCounts(t *testing.T, runs ...stateport.AssistStatsRun) model.AssistStatsCounts {
	t.Helper()
	var aggregate stateport.AssistStatsAccumulator
	if _, err := aggregate.Add(t.Context(), runs); err != nil {
		t.Fatal(err)
	}
	counts, _ := aggregate.Result()
	return counts
}
