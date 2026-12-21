package api_test

import (
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
)

func TestRunNextPreservedAcrossHTTPAndMCP(t *testing.T) {
	next := stepmodel.NextCall("run_logs", map[string]any{"id": "12345678"})
	run := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunFailed, Next: next, Failure: &stepmodel.FailureRecord{Name: "unit tests"}}}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: run}
		b.CommitStatus.Handler = &fake.Handler[apicontract.StatusArgs, stepmodel.RunSummary]{Value: run.RunSummary}
		b.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Runs: []apicontract.RunRecord{run}}}
	})
	for _, path := range []string{"/api/runs/12345678", "/api/runs"} {
		reply := request(f, "GET", path, nil)
		if reply.Code != 200 || !strings.Contains(reply.Body.String(), `"next":{"name":"run_logs"`) || !strings.Contains(reply.Body.String(), `"failed_step_name":"unit tests"`) {
			t.Fatal(path, reply.Code, reply.Body.String())
		}
	}
	for tool, args := range map[string]map[string]any{
		"run_get":       {"id": "12345678"},
		"commit_status": {"ref": "aaaaaaaa"},
	} {
		reply := rpc(f, tool, args)
		if reply.Code != 200 || !strings.Contains(reply.Body.String(), `"next":{"name":"run_logs"`) {
			t.Fatal(reply.Code, reply.Body.String())
		}
	}
	for _, view := range []string{"dashboard", "full"} {
		reply := request(f, "GET", "/api/runs/12345678?view="+view, nil)
		if reply.Code != 200 || !strings.Contains(reply.Body.String(), `"next_display":"oberth log 12345678"`) {
			t.Fatal(view, reply.Code, reply.Body.String())
		}
	}
}

func TestRunPageShowsTheServersPushAdvice(t *testing.T) {
	for before, want := range map[string]string{"push_resume": "oberth.resume=1", "push_full_run": "oberth.run=1"} {
		next := stepmodel.NextCall("run_logs", map[string]any{"id": "12345678"})
		next.Before = before
		f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
			run := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunFailed, Next: next}}
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: run}
		})
		reply := request(f, "GET", "/api/runs/12345678?view=dashboard", nil)
		if reply.Code != 200 || !strings.Contains(reply.Body.String(), `"next_display":"git push oberth HEAD -o `+want+`"`) {
			t.Fatal(before, reply.Code, reply.Body.String())
		}
	}
}

func TestRunDashboardShowsResumeCollectionDelay(t *testing.T) {
	const want = "run is still finishing; resume possible in about 57 s"
	next := stepmodel.NextCall("run_logs", map[string]any{"id": "12345678"})
	next.Before, next.Message = stepmodel.BeforeResumeFinishing, want
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		run := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunFailed, Next: next}}
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: run}
	})
	reply := request(f, "GET", "/api/runs/12345678?view=dashboard", nil)
	if reply.Code != 200 || !strings.Contains(reply.Body.String(), `"next_display":"`+want+`"`) {
		t.Fatal(reply.Code, reply.Body.String())
	}
}
