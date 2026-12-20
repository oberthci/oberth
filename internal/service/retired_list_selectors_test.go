package service_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
)

func TestRetiredListSelectorsNameTheirReplacement(t *testing.T) {
	p := people(t)
	who := adminCaller()
	who.CredentialID = "test-credential"
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	for _, tc := range []struct {
		tool, path, field, value string
		mcpValue                 any
		remedy                   string
	}{
		{"issue_list", "/api/issues", "view", "working", "working", "open, in-progress, idle, backlog or closed"},
		{"issue_list", "/api/issues", "view", "review", "review", "open, in-progress, idle, backlog or closed"},
		{"issue_list", "/api/issues", "view", "all", "all", "open, in-progress, idle, backlog or closed"},
		{"issue_list", "/api/issues", "work_status", "waiting", "waiting", "Use view"},
		{"issue_list", "/api/issues", "working", "true", true, "view=in-progress"},
		{"run_list", "/api/runs", "view", "history", "history", "all, running, held, failed-today or passed-today"},
		{"run_list", "/api/runs", "repos", repository, []string{repository}, "Use repo"},
	} {
		t.Run(tc.tool+"/"+tc.field+"/"+tc.value, func(t *testing.T) {
			query := url.Values{tc.field: {tc.value}}
			reply := scopedHTTPRequest(server, "GET", tc.path+"?"+query.Encode(), "")
			if reply.Code != 400 {
				t.Fatal(reply.Code, reply.Body.String())
			}
			assertSelectorRemedy(t, reply.Body.Bytes(), tc.remedy)
			args, err := json.Marshal(map[string]any{tc.field: tc.mcpValue})
			if err != nil {
				t.Fatal(err)
			}
			raw := scopeMCPBody(t, scopedMCPRequest(server, tc.tool, string(args)))
			assertSelectorRemedy(t, []byte(raw), tc.remedy)
		})
	}
	raw := scopeMCPBody(t, scopedMCPRequest(server, "issue_update", `{"id":1,"work_status":"review"}`))
	assertSelectorRemedy(t, []byte(raw), "issue lock --release")
}

func assertSelectorRemedy(t *testing.T, raw []byte, want string) {
	t.Helper()
	var problem struct{ Code, Remedy string }
	if err := json.Unmarshal(raw, &problem); err != nil || problem.Code != "invalid_input" || !strings.Contains(problem.Remedy, want) || strings.Contains(problem.Remedy, "\n") {
		t.Fatalf("wanted one-line replacement %q: %s (%v)", want, raw, err)
	}
}
