package store

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestCPUHistoryUsesFiveFinishedRepositoryStepSamples(t *testing.T) {
	s := testStore(t)
	var repo int64
	for i, rate := range []float64{0, 0, .06, .07, .08, .09, .10} {
		r := cpuSampleRun(t, s, fmt.Sprintf("cpu-%d", i))
		repo = r.RepositoryID
		usage := &stepmodel.CPUUsage{CPUSeconds: rate * float64(i+1), WallSeconds: float64(i + 1)}
		cpuHistoryRun(t, s, r, cpuHistorySample{"build", usage, true})
		got, err := s.TypicalCPU(t.Context(), repo, []string{"build"})
		requireOK(t, err)
		if i < 4 && len(got) != 0 {
			t.Fatal("insufficient history warned", got)
		}
	}
	for _, kind := range []string{"running", "missing", "invalid", "other step", "other repo"} {
		r := cpuSampleRun(t, s, "cpu-"+kind)
		usage := &stepmodel.CPUUsage{CPUSeconds: 100, WallSeconds: 1}
		name := "build"
		if kind == "missing" {
			usage = nil
		}
		if kind == "invalid" {
			usage.WallSeconds = 0
		}
		if kind == "other step" {
			name = "test"
		}
		cpuHistoryRun(t, s, r, cpuHistorySample{name, usage, kind != "running"})
		if kind == "other repo" {
			_, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, "origin/team/other")
			requireOK(t, err)
			_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET repo_id=(SELECT id FROM repositories WHERE canonical=?) WHERE id=?`, "origin/team/other", r.ID)
			requireOK(t, err)
		}
	}
	got, err := s.TypicalCPU(t.Context(), repo, []string{"build", "test", "absent"})
	requireOK(t, err)
	if len(got) != 1 || math.Abs(got["build"]-.08) > 1e-12 {
		t.Fatal("history scope, ratio or latest-five median changed", got)
	}
	checkCPUHistoryAdmission(t, s, repo)
}

func checkCPUHistoryAdmission(t *testing.T, s *Store, repo int64) {
	t.Helper()
	request := admissioncontract.PrepareRequest{Mode: admissioncontract.ModeInspect, Repository: "origin/team/repo", Trigger: model.TriggerBranch, SelectedFile: ".oberth/build.yaml", Document: []byte(`{"apiVersion":"argoproj.io/v1alpha1","kind":"Workflow","spec":{"entrypoint":"build","templates":[{"name":"build","container":{"image":"example.test/image:1","command":["true"],"resources":{"requests":{"cpu":"1000m"}}}}]}}`), IdentityRequest: admissioncontract.IdentityRequest{Namespace: "ci", PipelineAccount: "ci-step"}}
	hooks := admissioncontract.PrepareHooks{VerifyIdentities: func(_ context.Context, r admissioncontract.IdentityRequest) (admissioncontract.IdentityEvidence, error) {
		return admissioncontract.IdentityEvidence{Namespace: r.Namespace, Pipeline: admissioncontract.AccountEvidence{Name: r.PipelineAccount, UID: "step-uid"}, State: admissioncontract.StateVerified}, nil
	}, TypicalCPU: func(ctx context.Context, names []string) map[string]float64 {
		history, err := s.TypicalCPU(ctx, repo, names)
		requireOK(t, err)
		return history
	}}
	prepared, err := argoworkflow.Prepare(t.Context(), request, argoworkflow.Policy{}, hooks)
	requireOK(t, err)
	if findings := prepared.View().Findings; len(findings) != 1 || findings[0].Code != "cpu_request" {
		t.Fatal("crafted durable history did not warn", findings)
	}
}

type cpuHistorySample struct {
	name     string
	usage    *stepmodel.CPUUsage
	finished bool
}

func cpuHistoryRun(t *testing.T, s *Store, r stateport.Run, sample cpuHistorySample) {
	t.Helper()
	value := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "cpu", Sequence: 1, Cutoff: new(s.options.Clock()), Attempts: []stepmodel.NativeAttemptTiming{{PodUID: "pod", Containers: []stepmodel.NativeContainerTiming{{Name: "main", CPU: sample.usage}}}}}
	requireOK(t, s.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: value, Steps: map[string]stepmodel.NativeTiming{"build": value}}))
	// The projected name is the key used by history, independently of its path.
	steps := []stepmodel.RunStep{{Path: "build", Name: sample.name, Status: stepmodel.StepPassed}}
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO native_steps VALUES(?,?) ON CONFLICT(run_id) DO UPDATE SET value=excluded.value`, r.ID, encode(steps))
	requireOK(t, err)
	if sample.finished {
		requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	}
}

func TestCPUAdvisoryPersistsWithoutLoadingAdmission(t *testing.T) {
	s := testStore(t)
	_, input := accepted(t, s, "cpu-seed")
	view := input.Prepared.View()
	view.RunID = "cpu-warning"
	view.Findings = []admissioncontract.Finding{{Advisory: true, Path: "build", Code: "cpu_request", Reason: "CPU request exceeds typical use", Remedy: "CPU request 1000m; typical use 80m"}}
	var err error
	input.Prepared, err = admissioncontract.Seal(view)
	requireOK(t, err)
	input.Request.ReceiveID = "receive-cpu-warning"
	_, err = acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	got, err := s.LookupRun(t.Context(), nil, view.RunID)
	requireOK(t, err)
	if len(got.Findings) != 1 || got.Findings[0] != view.Findings[0] || got.Admission.Workflow != nil {
		t.Fatal("advisory was lost or loaded full admission", got)
	}
}

func cpuSampleRun(t *testing.T, s *Store, id string) stateport.Run {
	t.Helper()
	r, _ := accepted(t, s, strings.ReplaceAll(id, " ", "-"))
	binding := runBinding(r)
	binding.Workflow.Name = "workflow-" + r.ID
	binding.Workflow.UID = "uid-" + r.ID
	requireOK(t, s.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, binding))
	r, err := s.Run(t.Context(), r.ID)
	requireOK(t, err)
	return r
}

func TestCPUHistoryCountsDistinctRuns(t *testing.T) {
	s := testStore(t)
	r := cpuSampleRun(t, s, "cpu-fanout")
	value := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "cpu", Sequence: 1, Cutoff: new(s.options.Clock()), Attempts: []stepmodel.NativeAttemptTiming{{PodUID: "pod", Containers: []stepmodel.NativeContainerTiming{{Name: "main", CPU: &stepmodel.CPUUsage{CPUSeconds: .8, WallSeconds: 10}}}}}}
	batch := stateport.NativeTimingBatch{RunID: r.ID, Workflow: value, Steps: map[string]stepmodel.NativeTiming{}}
	var steps []stepmodel.RunStep
	for i := range 5 {
		path := fmt.Sprintf("build/%d", i)
		batch.Steps[path] = value
		steps = append(steps, stepmodel.RunStep{Path: path, Name: "build", Status: stepmodel.StepPassed})
	}
	requireOK(t, s.SaveNativeTiming(t.Context(), batch))
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO native_steps VALUES(?,?)`, r.ID, encode(steps))
	requireOK(t, err)
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	history, err := s.TypicalCPU(t.Context(), r.RepositoryID, []string{"build"})
	requireOK(t, err)
	if len(history) != 0 {
		t.Fatal("one fanout run counted as five history samples", history)
	}
}

func TestCPUHistoryRecentRunWindow(t *testing.T) {
	s := testStore(t)
	var repo int64
	for i := range 5 {
		r := cpuSampleRun(t, s, fmt.Sprintf("window-sample-%d", i))
		repo = r.RepositoryID
		cpuHistoryRun(t, s, r, cpuHistorySample{"build", &stepmodel.CPUUsage{CPUSeconds: .08, WallSeconds: 1}, true})
	}
	// Runs without matching samples still consume the 64-finished-run window.
	for i := range 59 {
		r := cpuSampleRun(t, s, fmt.Sprintf("window-empty-%d", i))
		cpuHistoryRun(t, s, r, cpuHistorySample{"other", nil, true})
	}
	got, err := s.TypicalCPU(t.Context(), repo, []string{"build"})
	requireOK(t, err)
	if got["build"] != .08 {
		t.Fatal("oldest run inside the window was lost", got)
	}
	r := cpuSampleRun(t, s, "window-boundary")
	cpuHistoryRun(t, s, r, cpuHistorySample{"other", nil, true})
	got, err = s.TypicalCPU(t.Context(), repo, []string{"build"})
	requireOK(t, err)
	if len(got) != 0 {
		t.Fatal("sample outside the 64-run window was read", got)
	}
}

func TestCPUHistoryLatestAttemptWins(t *testing.T) {
	s := testStore(t)
	var repo int64
	for i := range 5 {
		r := cpuSampleRun(t, s, fmt.Sprintf("attempt-%d", i))
		repo = r.RepositoryID
		cpuHistoryRun(t, s, r, cpuHistorySample{"build", &stepmodel.CPUUsage{CPUSeconds: .01, WallSeconds: 1}, true})
		// Preserve the first attempt and append a successful retry with different use.
		_, err := s.writer.ExecContext(t.Context(), `UPDATE native_timing SET value=json_set(value,'$.attempts[#]',json_set(json_extract(value,'$.attempts[0]'),'$.pod_uid','retry','$.containers[0].cpu.cpu_seconds',0.08)) WHERE run_id=? AND kind='step'`, r.ID)
		requireOK(t, err)
	}
	got, err := s.TypicalCPU(t.Context(), repo, []string{"build"})
	requireOK(t, err)
	if got["build"] != .08 {
		t.Fatal("latest attempt did not supply the sample", got)
	}
}

func TestCPUHistoryOnlyPassedSteps(t *testing.T) {
	s := testStore(t)
	var repo int64
	for i := range 10 {
		r := cpuSampleRun(t, s, fmt.Sprintf("passed-step-%d", i))
		repo = r.RepositoryID
		rate := .08
		if i >= 5 {
			rate = .001 // An early failure must not look like typical command use.
		}
		cpuHistoryRun(t, s, r, cpuHistorySample{"build", &stepmodel.CPUUsage{CPUSeconds: rate, WallSeconds: 1}, true})
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='failed' WHERE id=?`, r.ID)
		requireOK(t, err)
		if i >= 5 {
			_, err = s.writer.ExecContext(t.Context(), `UPDATE native_steps SET value=json_set(value,'$[0].status','failed') WHERE run_id=?`, r.ID)
			requireOK(t, err)
		}
	}
	got, err := s.TypicalCPU(t.Context(), repo, []string{"build"})
	requireOK(t, err)
	if got["build"] != .08 {
		t.Fatal("failed step counted or passed step in failed run lost", got)
	}
}
