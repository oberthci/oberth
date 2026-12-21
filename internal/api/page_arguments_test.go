package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRetiredListArgumentsUseNormalUnknownFieldRefusal(t *testing.T) {
	f := setup(t, nil)
	for _, item := range []struct {
		tool, path, field string
		value             any
	}{
		{"issue_list", "/api/issues", "working", true},
		{"issue_list", "/api/issues", "work_status", "waiting"},
		{"issue_update", "", "work_status", "waiting"},
		{"run_list", "/api/runs", "repos", []string{"widget"}},
	} {
		reply := rpc(f, item.tool, map[string]any{item.field: item.value})
		if !strings.Contains(reply.Body.String(), "A JSON field is unknown.") {
			t.Errorf("%s %s: %s", item.tool, item.field, reply.Body)
		}
		if item.path != "" {
			reply = request(f, http.MethodGet, item.path+"?"+item.field+"=widget", nil)
			if reply.Code != http.StatusBadRequest || !strings.Contains(reply.Body.String(), "Invalid request argument: "+item.field+".") {
				t.Errorf("%s: HTTP %d: %s", item.path, reply.Code, reply.Body)
			}
		}
	}
}

func TestHeldRunningViewIsEmpty(t *testing.T) {
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunList.Handler = apicontract.HandlerFunc[apicontract.RunListArgs, apicontract.RunPage](func(_ context.Context, _ apicontract.Caller, q apicontract.RunListArgs) (apicontract.Call[apicontract.RunPage], error) {
			if q.Held && q.View == "running" {
				return nil, publicerr.New(publicerr.InvalidInput, "Invalid field: view.", "Correct the named field and retry.", nil)
			}
			return func(context.Context) (apicontract.RunPage, error) {
				return apicontract.RunPage{
					Total: 2, Offset: 1, NextAfter: "12345678",
					Runs:   []apicontract.RunRecord{{RunSummary: stepmodel.RunSummary{ID: "12345678"}}},
					Counts: stateport.RunListCounts{Views: map[string]int{"running": 2}, Repositories: map[string]int{"origin/team/widget": 2}},
				}, nil
			}, nil
		})
	})
	for _, reply := range []string{
		request(f, http.MethodGet, "/api/runs?view=running&held=true", nil).Body.String(),
		rpc(f, "run_list", map[string]any{"view": "running", "held": true}).Body.String(),
	} {
		if !strings.Contains(reply, `"runs":[]`) || !strings.Contains(reply, `"total":0`) || !strings.Contains(reply, `"offset":0`) || strings.Contains(reply, "next_after") || !strings.Contains(reply, `"repositories":{}`) || !strings.Contains(reply, `"running":2`) {
			t.Errorf("expected empty page: %s", reply)
		}
	}
	assertSuccess(t, rpc(f, "run_list", map[string]any{"view": "held", "held": true}))
}

func TestRunListDayViewNamesRequiredSince(t *testing.T) {
	f := setup(t, nil)
	for _, view := range []string{"failed-today", "passed-today"} {
		const reason = "This view requires since."
		reply := request(f, http.MethodGet, "/api/runs?view="+view, nil)
		if reply.Code != http.StatusBadRequest || !strings.Contains(reply.Body.String(), reason) {
			t.Errorf("HTTP %s: %d %s", view, reply.Code, reply.Body)
		}
		reply = rpc(f, "run_list", map[string]string{"view": view})
		if !strings.Contains(reply.Body.String(), reason) {
			t.Errorf("MCP %s: %s", view, reply.Body)
		}
		assertSuccess(t, rpc(f, "run_list", map[string]string{"view": view, "since": "2026-12-20T00:00:00Z"}))
	}
}
