package service_test

import (
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFailureEvidenceReachesAuthorizedRunReaders(t *testing.T) {
	for _, reader := range []actor.Actor{caller(), admin()} {
		f := setup(t)
		r := f.seed(stepmodel.RunFailed)
		r.Origin.WorkflowUID = "own-workflow"
		d := &stepmodel.NativeDiagnostic{Cause: "oom", Source: "pod", WorkflowUID: "own-workflow", Evidence: "Container: main OOMKilled memory cgroup exceeded\nPod event: OOMKilling memory limit reached"}
		r.Diagnostic = d
		f.store.native.SeedRun(r)
		f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepFailed, DisplayReason: "out of memory", Diagnostic: d}})
		get, err := f.s.RunGet(t.Context(), reader, viewQuery{ID: r.ID})
		if err != nil {
			t.Fatal(err)
		}
		for _, detail := range []string{get.Detail, get.Steps[0].Detail} {
			if reader.Admin && !strings.Contains(detail, "Failure evidence:\n"+d.Evidence) || !reader.Admin && (strings.Contains(detail, d.Evidence) || !strings.Contains(detail, "detail withheld: admin only") || !strings.Contains(detail, "ask the operator for the raw evidence")) {
				t.Fatal("run detail lost captured evidence", detail)
			}
		}
		if d.Evidence == "" {
			t.Fatal("view mutated stored diagnostic")
		}
	}
}

func TestFailureEvidenceStaysInsideRunScope(t *testing.T) {
	f := setup(t)
	hidden := f.seed(stepmodel.RunFailed)
	hidden.ID, hidden.Repo = strings.Repeat("b", 32), "private/team/hidden"
	hidden.Diagnostic = &stepmodel.NativeDiagnostic{Cause: "oom", Source: "pod", Evidence: "private failure evidence"}
	f.store.native.SeedRepository(stateport.Repository{Upstream: "private", Name: "hidden", Canonical: hidden.Repo})
	f.store.native.SeedRun(hidden)
	_, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: hidden.ID})
	requireCode(t, err, publicerr.NotFound)
	shown, err := f.s.RunGet(t.Context(), admin(), viewQuery{ID: hidden.ID})
	if err != nil || !strings.Contains(shown.Detail, "private failure evidence") {
		t.Fatal(shown, err)
	}
}

func TestWaitFailureReasonReachesPublicReaders(t *testing.T) {
	const reason = "wait container failed to report result"
	const raw = "private executor output"
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	step := stepmodel.RunStep{
		Path: "build", Name: "build", Status: stepmodel.StepFailed, DisplayReason: reason,
		Detail: raw, Diagnostic: &stepmodel.NativeDiagnostic{Source: "pod", Evidence: raw},
	}
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{step})
	finish := service.FinishedRun{RunID: r.ID, Status: stepmodel.RunFailed, Reason: reason, Detail: raw}
	if err := f.s.Finished(t.Context(), finish); err != nil {
		t.Fatal(err)
	}
	run, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || len(run.Steps) != 1 {
		t.Fatal("expected one failed step", err)
	}
	if run.DisplayReason != reason || run.Steps[0].DisplayReason != reason {
		t.Errorf("run reason %q, step reason %q", run.DisplayReason, run.Steps[0].DisplayReason)
	}
	page, err := f.s.EventsSince(t.Context(), caller(), eventsInput{Kinds: []model.EventKind{model.EventRunFinished}})
	if err != nil || len(page.Events) != 1 || page.Events[0].Summary != reason {
		t.Errorf("finished event lost the wait failure: %+v, %v", page, err)
	}
	if strings.Contains(run.Detail+run.Steps[0].Detail, raw) {
		t.Error("public failure detail contains private executor output")
	}
}

func TestWaitFailureLogReasonRequiresExactMatch(t *testing.T) {
	step := stepmodel.RunStep{
		Status: stepmodel.StepFailed, DisplayReason: "wait container failed to report result",
		Detail: "private executor output", Diagnostic: &stepmodel.NativeDiagnostic{Source: "pod", Evidence: "raw"},
	}
	meta := service.NativeLogMeta(step, logcontract.Meta{})
	if meta.Reason != step.DisplayReason || meta.Detail != "" {
		t.Errorf("expected only the public reporting failure, got %+v", meta)
	}
	step.DisplayReason += "!"
	if got := service.NativeLogMeta(step, logcontract.Meta{}).Reason; got != "" {
		t.Errorf("accepted a non-catalogue reason %q", got)
	}
}

func TestFailureEvidenceLeavesLogMetadataUnchanged(t *testing.T) {
	step := stepmodel.RunStep{DisplayReason: "out of memory", Diagnostic: &stepmodel.NativeDiagnostic{Cause: "oom", Source: "pod", Evidence: "captured failure evidence"}}
	before := service.NativeLogMeta(step, logcontract.Meta{})
	step.Diagnostic.Evidence = ""
	after := service.NativeLogMeta(step, logcontract.Meta{})
	if !reflect.DeepEqual(before, after) || strings.Contains(before.Detail, "captured failure evidence") {
		t.Fatal("run evidence changed log metadata", before, after)
	}
}

func TestFailureEvidenceFactsRequireBindingAndCatalogue(t *testing.T) {
	for _, bound := range []bool{false, true} {
		f := setup(t)
		r := f.seed(stepmodel.RunFailed)
		r.Origin.WorkflowUID = "own-workflow"
		d := &stepmodel.NativeDiagnostic{Source: "workflow", WorkflowUID: "foreign-workflow", Evidence: "RAW_SENTINEL", FailureFacts: []stepmodel.FailureFact{
			{Kind: "Workflow", UID: "own-workflow", Reason: "FailedCreate", Count: 2},
			{Kind: "Pod", UID: "own-pod", Reason: "OOMKilled", ExitCode: new(int32(137))},
			{Kind: "Workflow", Reason: "password=SECRET_SENTINEL"},
			{Kind: "Node-SENTINEL", Reason: "FailedCreate"},
		}}
		if bound {
			d.WorkflowUID = "own-workflow"
		}
		r.Diagnostic = d
		f.store.native.SeedRun(r)
		get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(get)
		if strings.Contains(string(body), "SENTINEL") {
			t.Fatal("captured text disclosed", string(body))
		}
		if bound {
			if get.Diagnostic == nil || len(get.Diagnostic.FailureFacts) != 2 || !strings.Contains(get.Detail, "Workflow FailedCreate") || !strings.Contains(get.Detail, "Pod OOMKilled exit 137") {
				t.Fatal("safe structured facts missing", get)
			}
		} else if get.Diagnostic != nil && len(get.Diagnostic.FailureFacts) != 0 {
			t.Fatal("foreign binding disclosed", get)
		}
	}
}

func TestFailureEvidenceDisclosureAcrossReadViews(t *testing.T) {
	for _, reader := range []actor.Actor{caller(), admin()} {
		f := setup(t)
		r := f.seed(stepmodel.RunFailed)
		r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "workflow", Evidence: "RAW_SENTINEL"}
		f.store.native.SeedRun(r)
		get, err := f.s.RunGet(t.Context(), reader, viewQuery{ID: r.ID})
		if err != nil {
			t.Fatal(err)
		}
		list, err := f.s.RunList(t.Context(), reader, viewQuery{})
		if err != nil {
			t.Fatal(err)
		}
		wait, err := f.s.RunWait(t.Context(), reader, viewQuery{ID: r.ID}, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		events, err := f.s.EventsSince(t.Context(), reader, eventsInput{})
		if err != nil {
			t.Fatal(err)
		}
		if !reader.Admin {
			for _, value := range []any{get, list, wait, events} {
				assertNativeDisclosure(t, value)
			}
		}

		if reader.Admin && !strings.Contains(get.Detail, "RAW_SENTINEL") {
			t.Fatal("admin lost raw text", get)
		}
	}
}

func TestFailureEvidenceAdminRevokedBeforeDelivery(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "workflow", Evidence: "RAW_SENTINEL"}
	f.store.native.SeedRun(r)
	f.c.Logs = ports.LogsFuncs{UsageFunc: func(_ context.Context, _ stateport.Run) (logcontract.Usage, error) {
		f.store.mu.Lock()
		demoted := admin()
		demoted.Admin = false
		f.store.Actors[demoted.Fingerprint] = demoted
		f.store.mu.Unlock()
		return logcontract.Usage{}, nil
	}}
	f.restart(t)
	read, err := f.s.PrepareRunGet(t.Context(), apicontract.Caller{Actor: admin()}, apicontract.RunGetArgs{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	get, err := read(t.Context())
	if err == nil || get.ID != "" {
		t.Fatalf("demoted reader received prepared raw evidence: %+v %v", get, err)
	}
}

func TestFailureEvidenceFactsWithoutMessage(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Origin.WorkflowUID = "own-workflow"
	r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "workflow", WorkflowUID: "own-workflow", FailureFacts: []stepmodel.FailureFact{{Kind: "Workflow", UID: "own-workflow", Reason: "FailedCreate", Count: 1}}}
	f.store.native.SeedRun(r)
	get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || get.Diagnostic == nil || len(get.Diagnostic.FailureFacts) != 1 || !strings.Contains(get.Detail, "Workflow FailedCreate") {
		t.Fatal("message absence hid typed facts", get, err)
	}
}

func TestFailureEvidenceWaitAdminRevokedBeforeDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		r := f.seed(stepmodel.RunRunning)
		r.Origin.AssistRequested = true
		r.Origin.WorkflowName, r.Origin.WorkflowUID = "workflow", "workflow-uid"
		r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "workflow", Evidence: "RAW_SENTINEL"}
		f.store.native.SeedRun(r)
		holds, deliveries := f.c.Holds, 0
		f.c.Holds = ports.HoldExecFuncs{AbandonFunc: holds.Abandon, ExecFunc: holds.Exec, ListFunc: func(ctx context.Context, run stateport.Run) ([]model.LiveHold, error) {
			deliveries++
			if deliveries == 2 {
				f.store.mu.Lock()
				demoted := admin()
				demoted.Admin = false
				f.store.Actors[demoted.Fingerprint] = demoted
				f.store.mu.Unlock()
			}
			return holds.List(ctx, run)
		}}
		f.restart(t)
		result, err := f.s.RunWait(t.Context(), admin(), viewQuery{ID: r.ID}, time.Second)
		if deliveries != 2 || err == nil || result.Run != nil {
			t.Fatalf("demoted wait reader received raw snapshot: %+v %v deliveries=%d", result.Run, err, deliveries)
		}
	})
}

func TestFailureEvidenceTaskRoleBoundaryUnchanged(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	if _, err := f.s.ReadTask(t.Context(), workerCaller(), task.TaskID, true); err != nil {
		t.Fatal(err)
	}
	f.store.mu.Lock()
	changed := f.store.Actors[caller().Fingerprint]
	changed.Admin = true
	f.store.Actors[changed.Fingerprint] = changed
	f.store.mu.Unlock()
	if _, err := f.s.ReadTask(t.Context(), workerCaller(), task.TaskID, false); err == nil {
		t.Fatal("role change exposed cached task result")
	}
}
