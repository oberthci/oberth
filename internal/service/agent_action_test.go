package service_test

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestAgentActionsPublicAPIAndScopedRoster(t *testing.T) {
	p, server, _ := agentBookingServer(t)
	issue := createTask(t, p, "origin", "visible task")
	holder := bookingCaller()
	leaseClaim(t, p, holder, apicontract.IssueLockArgs{ID: issue.ID, Agent: "lane"})
	server.ObservePush(holder.Actor, "lane", "")
	assertClaimWithoutLease(t, server, issue.ID)

	t.Setenv("OBERTH_AGENT", "lane")
	t.Setenv("OBERTH_ISSUE", strconv.FormatInt(issue.ID, 10))
	peer := startBookingBridge(t, server.Handler(), "anthropic", false)
	f := agentActionFixture{server: server, issue: issue}
	at := p.f.c.Now()
	f.check(t, "server/discover", at)
	peer.call(t, "tools/call", map[string]any{"name": "issue_list", "arguments": map[string]string{"query": "private-ref private-token"}})
	f.check(t, "issue_list", at)
	peer.call(t, "tools/call", map[string]any{"name": "private-token", "arguments": map[string]string{}})
	f.check(t, "issue_list", at)
	peer.close(t)
}

func assertClaimWithoutLease(t *testing.T, server *api.Server, id int64) {
	t.Helper()
	page := issueBookingWire(t, server.Handler(), "/api/issues?workspace=true&view=in-progress")
	if page.Agents.Count != 1 || len(page.Agents.Rows) != 1 || page.Agents.Rows[0].State != "gone" || page.Counts.Views["in-progress"] != 1 || len(page.Issues) != 1 || page.Issues[0].ID != id || page.Issues[0].Lock == nil {
		t.Fatalf("a push claim must count its agent once, without a connection: %+v", page)
	}
}

type agentActionFixture struct {
	server *api.Server
	issue  model.Issue
}

func (f agentActionFixture) check(t *testing.T, operation string, at time.Time) {
	t.Helper()
	r := httptest.NewRequest("GET", "/api/issues?workspace=true&limit=1", nil)
	r.Header.Set("Authorization", "Bearer observer")
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	var page apicontract.IssuePage
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != 200 || page.Agents == nil || len(page.Agents.Rows) != 1 {
		t.Fatalf("roster: %d %s %v", w.Code, w.Body.String(), err)
	}
	row := page.Agents.Rows[0]
	if page.Agents.Count != 1 || row.Agent != "lane" || row.State != "connected" || !reflect.DeepEqual(row.Issues, []int64{f.issue.ID}) {
		t.Fatalf("row: %+v", row)
	}
	action := &model.AgentAction{Operation: operation, At: at}
	if !reflect.DeepEqual(row.LastAction, action) {
		t.Fatalf("action: %+v, want %+v", row.LastAction, action)
	}
	for _, value := range []string{"private-ref", "private-token", "private-request", "private-session-0001"} {
		if strings.Contains(w.Body.String(), value) {
			t.Fatalf("request data leaked: %s", w.Body.String())
		}
	}
}
