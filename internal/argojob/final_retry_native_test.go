package argojob_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/store/storetest"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestFinalRetryNative(t *testing.T) {
	// Serial: t.Setenv changes the outer step environment and each clock mode.
	t.Setenv("OBERTH_HOLD_SOURCE", "1")
	t.Setenv("OBERTH_HOLD_INPUTS", "[]")
	t.Setenv("OBERTH_HOLD_PATCH_ONLY", "1")
	t.Setenv("OBERTH_SECRETSTORE_CONFIG", "/outer-step/config")
	fixtures := make(map[string]*retryEvidenceFixture)
	for _, clockMode := range []string{"current", "stale"} {
		for _, outcome := range []string{"passes-on-retry", "holds-on-last"} {
			t.Run(clockMode+"/"+outcome, func(t *testing.T) {
				t.Setenv("OBERTH_FINAL_RETRY_CLOCK", clockMode)
				checkFinalRetryNative(t, outcome, fixtures)
			})
		}
	}
}

func checkFinalRetryNative(t *testing.T, outcome string, fixtures map[string]*retryEvidenceFixture) {
	t.Helper()
	directory := t.TempDir()
	cases := map[wf.RetryPolicy]*retryEvidenceFixture{}
	policies := []wf.RetryPolicy{wf.RetryPolicyOnTransientError, wf.RetryPolicyOnFailure, wf.RetryPolicyAlways}
	for _, policy := range policies {
		p := retryNativeAdmission(t, policy)
		view := p.View()
		if fixtures[view.Digest] == nil {
			fixtures[view.Digest] = newRetryEvidenceFixture(t, p)
		}
		cases[policy] = fixtures[view.Digest]
		compositionOK(t, os.WriteFile(filepath.Join(directory, string(policy)+".json"), cases[policy].workflow, 0600))
	}
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthFinalRetryHold$", "-test.v")
	command.Env = append(command.Env, "OBERTH_FINAL_RETRY_CASES="+directory, "OBERTH_FINAL_RETRY_HELPER="+os.Args[0], "OBERTH_FINAL_RETRY_CLOCK="+os.Getenv("OBERTH_FINAL_RETRY_CLOCK"), "OBERTH_FINAL_RETRY_OUTCOME="+outcome)
	raw, err := controllertest.Output(command)
	if err != nil {
		t.Fatalf("native final retry: %v\n%s", err, raw)
	}
	t.Log(string(raw))
	if outcome != "passes-on-retry" {
		return
	}
	for _, policy := range policies {
		raw, err := os.ReadFile(filepath.Join(directory, string(policy)+"-result.json"))
		compositionOK(t, err)
		for _, mode := range []string{"ordinary", "uncertain-pod", "potentially-held", "unknown-wrapper"} {
			t.Run(string(policy)+"/"+mode, func(t *testing.T) {
				var snapshot retrySnapshot
				compositionOK(t, json.Unmarshal(raw, &snapshot))
				checkFinalRetryEvidence(t, cases[policy], snapshot, mode)
			})
		}
	}
}

func retryNativeAdmission(t *testing.T, policy wf.RetryPolicy) *admissioncontract.PreparedAdmission {
	t.Helper()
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
	p := prepareCommandAdmission(t, w, runtimeconfig.SecretDelivery{BrokerAddress: "https://source.example", BrokerServerName: "source", BrokerCAPEM: "public-ca"})
	view := p.View()
	if len(view.Plan.Entries) != 1 || !view.Plan.Entries[0].HoldArmed || view.Plan.Entries[0].HoldRefusal != "" {
		t.Fatal("finite native retry not armed", view.Plan)
	}
	if !reflect.DeepEqual(view.Workflow.GetTemplateByName(leaf.Name).RetryStrategy, leaf.RetryStrategy) {
		t.Fatal("authored native retry strategy changed")
	}
	return p
}

type retryEvidenceFixture struct {
	baseline *storetest.Baseline
	runID    string
	workflow []byte
}

func newRetryEvidenceFixture(t *testing.T, p *admissioncontract.PreparedAdmission) *retryEvidenceFixture {
	t.Helper()
	f := &retryEvidenceFixture{runID: p.View().RunID}
	f.baseline = storetest.New(func(t *testing.T, path string) {
		compositionOK(t, os.Rename(compositionBaseline.Path(t), path))
		s, err := store.Open(t.Context(), path, store.DefaultOptions(compositionClock))
		compositionOK(t, err)
		defer func() { compositionOK(t, s.Close()) }()
		f.workflow = seedRetryEvidence(t, s, p)
	})
	f.baseline.Path(t)
	return f
}

func seedRetryEvidence(t *testing.T, s *store.Store, p *admissioncontract.PreparedAdmission) []byte {
	t.Helper()
	registerCompositionRepository(t, s, p.View().Repository)
	request := requestForProgress()
	request.Assist = new(true)
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &fake.Workflows{}
	_, err = newTestExecutor(t, argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}).Create(t.Context(), p)
	compositionOK(t, err)
	raw, err := json.Marshal(native.Object)
	compositionOK(t, err)
	return raw
}

type retrySnapshot struct {
	Workflow *wf.Workflow
	Pods     []*core.Pod
}

func checkFinalRetryEvidence(t *testing.T, f *retryEvidenceFixture, snapshot retrySnapshot, mode string) {
	t.Helper()
	w, pods := snapshot.Workflow, snapshot.Pods
	s, _ := openCompositionBaseline(t, f.baseline)
	native := &fake.Workflows{Object: w}
	receipts := retryPodReceipts(t, w, pods, mode)
	svc := conditionalService(t, s, s)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	calls := 0
	var finishErr error
	reporter := &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		defer cancel()
		calls++
		finishErr = svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
		return finishErr
	}}
	config := argojob.Config{Workflows: native, Cache: &fake.Cache{WorkflowObject: w, PodObjects: pods}, Infrastructure: receipts, Runs: s, Progress: s, Now: compositionClock, Reporter: reporter}
	if err := newTestExecutor(t, config).Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	compositionOK(t, finishErr)
	if calls != 1 {
		t.Fatal("terminal callback count", calls)
	}
	id := f.runID
	nodes, err := s.Nodes(t.Context(), id)
	compositionOK(t, err)
	if len(nodes) != 2 {
		t.Fatal("expected two durable native attempts", nodes)
	}
	slices.SortFunc(nodes, func(a, b stateport.Node) int { return a.Attempt - b.Attempt })
	first, second := nodes[0], nodes[1]
	if first.Attempt != 1 || first.Status != stepmodel.StepFailed || first.PodContinuity != (mode != "uncertain-pod") {
		t.Fatal("first native attempt differs", first)
	}
	if second.Attempt != 2 || second.Status != stepmodel.StepPassed || !second.PodContinuity {
		t.Fatal("second native attempt differs", second)
	}
	assertRetainedProofFinish(t, s, id, mode != "ordinary")
}

func retryPodReceipts(t *testing.T, w *wf.Workflow, pods []*core.Pod, mode string) *runlog.Store {
	t.Helper()
	live := w.DeepCopy()
	live.Status.Phase = wf.WorkflowRunning
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	t.Cleanup(func() { compositionOK(t, logs.Close()) })
	for _, pod := range pods {
		receipt, err := argojob.DeliveryIdentity(live, pod)
		compositionOK(t, err)
		receipt.Kind, receipt.Delivered = "pod", true
		receipt.StartedAt, receipt.FinishedAt = compositionClock(), compositionClock()
		if pod.Status.Phase == core.PodFailed {
			changeRetryEvidence(t, pod, &receipt, mode)
		}
		compositionOK(t, logs.RecordInfrastructure(t.Context(), receipt))
	}
	return logs
}

func changeRetryEvidence(t *testing.T, pod *core.Pod, receipt *runlog.InfrastructureReceipt, mode string) {
	t.Helper()
	switch mode {
	case "uncertain-pod":
		receipt.PodUID = "unobserved-original-pod"
	case "potentially-held", "unknown-wrapper":
		i := slices.IndexFunc(pod.Spec.Containers, func(c core.Container) bool { return c.Name == "main" })
		if i < 0 {
			t.Fatal("missing main container")
		}
		main := &pod.Spec.Containers[i]
		if mode == "unknown-wrapper" {
			main.Command = []string{"true"}
			return
		}
		j := slices.IndexFunc(main.Env, func(v core.EnvVar) bool { return v.Name == "OBERTH_HOLD_ATTEMPT" })
		if j < 0 {
			t.Fatal("missing native hold attempt")
		}
		main.Env[j].Value = "1"
	}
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
