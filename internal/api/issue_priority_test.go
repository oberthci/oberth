package api_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssuePriorityMCPAndREST(t *testing.T) {
	web := &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Value: apicontract.IssuePage{Counts: model.IssueCounts{Views: map[string]int{"open": 6}, Priorities: map[string]int{"high": 1, "medium": 2, "low": 3}}}}
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Views.Issues.Handler = web })
	for _, priority := range []string{"high", "medium", "low"} {
		create := map[string]any{"title": "Priority sample", "body": "Description", "priority": priority}
		update := map[string]any{"id": 1, "priority": priority}
		for _, test := range []struct {
			tool, path string
			args       map[string]any
		}{{"issue_create", "/api/issues", create}, {"issue_update", "/api/issues/update", update}} {
			assertSuccess(t, rpc(f, test.tool, test.args))
			raw, _ := json.Marshal(test.args)
			assertSuccess(t, request(f, "POST", test.path, raw))
		}
		assertSuccess(t, rpc(f, "issue_list", map[string]any{"priority": priority}))
		reply := request(f, "GET", "/api/issues?priority="+priority, nil)
		assertSuccess(t, reply)
		var page apicontract.IssuePage
		if err := json.Unmarshal(reply.Body.Bytes(), &page); err != nil || page.Counts.Priorities["high"] != 1 || page.Counts.Priorities["medium"] != 2 || page.Counts.Priorities["low"] != 3 {
			t.Fatal("REST counts lost", reply.Body.String(), err)
		}
	}
	checkPriorityInputs(t, f, web)
}

func checkPriorityInputs(t *testing.T, f *fixture, web *fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]) {
	t.Helper()
	creates, _, _ := f.bindings.IssueCreate.Handler.(*fake.Handler[apicontract.IssueCreateArgs, apicontract.IssueResult]).Observed()
	updates, _, _ := f.bindings.IssueUpdate.Handler.(*fake.Handler[apicontract.IssueUpdateArgs, apicontract.IssueResult]).Observed()
	lists, _, _ := f.bindings.IssueList.Handler.(*fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]).Observed()
	reads, _, _ := web.Observed()
	for i, priority := range []string{"high", "medium", "low"} {
		for _, j := range []int{2 * i, 2*i + 1} {
			if creates[j].Priority == nil || *creates[j].Priority != priority || updates[j].Priority == nil || *updates[j].Priority != priority {
				t.Fatal("write priority dropped", creates, updates)
			}
		}
		if lists[i].Priority != priority || reads[i].Priority != priority {
			t.Fatal("list priority dropped", lists, reads)
		}
	}
}
