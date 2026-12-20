package service_test

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUnifiedRunLogsResolvesBothSelectors(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.seed(stepmodel.RunRunning)
	f.logs.ReadFunc = func(_ context.Context, r stateport.Run, q apicontract.RunLogsArgs) (apicontract.LogResult, error) {
		if !reflect.DeepEqual([]any{r.ID, q.ID, q.Step, q.SourceUID, q.SourceGeneration, q.Raw}, []any{runID, runID, "build", "cursor", new(int64(2)), true}) {
			t.Errorf("log selection/options changed: %+v %+v", r, q)
		}
		return apicontract.LogResult{Content: "selected"}, nil
	}
	for _, selector := range []string{`"id":"` + runID[:8] + `"`, `"sha":"` + head[:8] + `","repo":"` + repository + `"`} {
		var q apicontract.RunLogsArgs
		if err := json.Unmarshal([]byte(`{`+selector+`,"step":"build","source_uid":"cursor","source_generation":2,"raw":true}`), &q); err != nil {
			t.Fatal(err)
		}
		call, err := f.s.PrepareRunLogs(t.Context(), workerCaller(), q)
		out, err := execute(t.Context(), call, err)
		if err != nil || out.ID != runID || out.Content != "selected" {
			t.Errorf("selector %s: %+v %v", selector, out, err)
		}
	}
}

func TestTerminalRetryGuidanceMatchesProducedAdvice(t *testing.T) {
	f := setup(t)
	r := seedResumeAdvice(f)
	r.CommitSHA, r.ObjectSHA = new(strings.Repeat("b", 40)), strings.Repeat("b", 40)
	r.Origin.AssistRequested, r.Origin.AssistDefault = true, true
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "test", Retry: stepmodel.RetryHint{Action: stepmodel.RetryNone}}
	f.store.native.SeedRun(r)
	seedLateFailureSteps(f, r)
	f.c.Git = resumeGit{f.c.Git, true}
	spy := &resumeStarterSpy{Starter: f.c.Starter}
	f.c.Starter = spy
	f.restart(t)
	view, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	if view.Advisory != pushResumeAdvice || nextTestText(view.Next) != "git push oberth HEAD -o oberth.resume=1" || spy.calls != 0 {
		t.Fatal("missing read-only retry advice", nextTestText(view.Next), spy.calls)
	}
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: r.ID, Commit: head})
	out, err := execute(t.Context(), call, err)
	if err != nil || out.Mode != "retry" || spy.calls != 1 {
		t.Fatal("explicit terminal retry failed", out, err, spy.calls)
	}
	skill, err := os.ReadFile("../api/skills/oberth-ci/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(skill), "only when the next line names run_resume or oberth.resume=1") {
		t.Fatalf("terminal retry guidance does not recognize produced offer %q", nextTestText(view.Next))
	}
}
