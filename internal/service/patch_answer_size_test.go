package service_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPatchedRunAnswersStayCompact(t *testing.T) {
	f, r := fortyStepPatchRun(t, stepmodel.RunPassed)
	for i := range 50 {
		row := r.Clone()
		row.ID = fmt.Sprintf("%032x", i+1)
		if i == 0 {
			row.ID = runID
		}
		f.store.native.SeedRun(row)
		f.store.native.SeedSteps(row.ID, r.Steps)
	}
	remote := quotaHTTPClient(t, f, workerCaller())
	raw := quotaCall[json.RawMessage](t, remote, "run_list", apicontract.RunListArgs{Limit: 50})
	if len(raw) >= 60000 {
		t.Errorf("50 rows: %d bytes, want <60000", len(raw))
	}
	var page struct {
		Runs []json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Runs) != 50 {
		t.Fatalf("got %d rows", len(page.Runs))
	}
	for _, row := range page.Runs {
		if len(row) >= 1500 {
			t.Errorf("row: %d bytes, want <1500", len(row))
		}
		if strings.Contains(string(row), "passed_before_patch") || strings.Contains(string(row), r.Steps[0].Path) {
			t.Error("summary repeats step names")
		}
	}
	t.Logf("run_list: row=%d bytes, 50 rows=%d bytes", len(page.Runs[0]), len(raw))
	checkFullPatchNames(t, f, r)
}

func checkFullPatchNames(t *testing.T, f *fixture, r stateport.Run) {
	t.Helper()
	remote := quotaHTTPClient(t, f, workerCaller())
	full := quotaCall[apicontract.RunRecord](t, remote, "run_get", apicontract.RunGetArgs{ID: runID, View: "full", StepOffset: 40})
	if !slices.Equal(full.PassedBeforePatch, r.Origin.PassedBeforePatch) {
		t.Fatal("full view lost names", full.PassedBeforePatch)
	}
	encoded, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range r.Origin.PassedBeforePatch {
		if strings.Count(string(encoded), path) != 1 {
			t.Fatalf("full view must return %q once", path)
		}
	}
	for _, view := range []string{"", "summary", "dashboard", "steps", "failed", "running"} {
		got := quotaCall[apicontract.RunRecord](t, remote, "run_get", apicontract.RunGetArgs{ID: runID, View: view})
		if len(got.PassedBeforePatch) != 0 {
			t.Errorf("view %q carries patch name list", view)
		}
	}
}

func TestPatchedRunWaitTimeoutStaysCompact(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, r := fortyStepPatchRun(t, stepmodel.RunRunning)
		useRealPatchStore(t, f, r)
		out, err := f.s.RunWait(t.Context(), caller(), viewQuery{ID: runID}, time.Second)
		if err != nil || !out.TimedOut || out.Run == nil {
			t.Fatal(out, err)
		}
		raw, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) >= 2000 {
			t.Errorf("timed-out wait: %d bytes, want <2000", len(raw))
		}
		if strings.Contains(string(raw), "passed_before_patch") || strings.Contains(string(raw), r.Origin.PassedBeforePatch[0]) {
			t.Error("wait repeats step names")
		}
		t.Logf("timed-out run_wait: %d bytes", len(raw))
	})
}

func TestPatchedRunTaskAnswersStayCompact(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, r := fortyStepPatchRun(t, stepmodel.RunRunning)
		start := rvNow()
		f.c.Now = func() time.Time { return at().Add(rvNow().Sub(start)) }
		useRealPatchStore(t, f, r)
		for _, tool := range []string{"run_wait", "commit_wait"} {
			var args any = apicontract.RunWaitArgs{ID: runID, TimeoutS: 1}
			if tool == "commit_wait" {
				args = apicontract.WaitArgs{Repo: repository, SHA: head, TimeoutS: 1}
			}
			task := createObservation(t, f, tool, args)
			done, err := f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			out := observationPayload[apicontract.WaitResult](t, done)
			if out.Run == nil || !out.TimedOut || len(out.Run.PassedBeforePatch) != 0 || !strings.Contains(out.Run.Detail, "Steps passed before patch: 40.") {
				t.Fatal("task lost compact qualification", out)
			}
		}
	})
}

func fortyStepPatchRun(t *testing.T, status stepmodel.RunStatus) (*fixture, stateport.Run) {
	t.Helper()
	f := finishedPatchRun(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status = status
	r.Origin.PassedBeforePatch, r.Admission.Plan.Entries, r.Steps = nil, nil, nil
	for i := range 40 {
		path := fmt.Sprintf("check-%02d-source-contract-and-integration-qualification", i)
		r.Origin.PassedBeforePatch = append(r.Origin.PassedBeforePatch, path)
		r.Admission.Plan.Entries = append(r.Admission.Plan.Entries, admissioncontract.PlanEntry{Path: path, Name: path, HoldEligible: true, HoldArmed: true})
		r.Steps = append(r.Steps, stepmodel.RunStep{Path: path, Name: path, Status: stepmodel.StepPassed})
	}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(runID, r.Steps)
	return f, r
}

func useRealPatchStore(t *testing.T, f *fixture, r stateport.Run) {
	t.Helper()
	state, path := landedStoreWithPath(t, f)
	landedRepository(t, state)
	b := batch(t)
	b.Runs[0].Request.Assist = new(true)
	view := landedAdmission(t, runID, b.Runs[0].Request).View()
	view.Plan = r.Admission.Plan
	var err error
	b.Runs[0].Prepared, err = admissioncontract.Seal(view)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	if err := state.SaveProgress(t.Context(), runID, stateport.Progress{Steps: r.Steps}); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	names, err := json.Marshal(r.Origin.PassedBeforePatch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(t.Context(), `UPDATE runs SET origin=json_set(origin,'$.passed_before_patch',json(?),'$.assisted',json('true')) WHERE id=?`, string(names), runID); err != nil {
		t.Fatal(err)
	}
	useNoticeStore(t, f, state)
}
