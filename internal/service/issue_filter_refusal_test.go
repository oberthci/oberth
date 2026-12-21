package service_test

import (
	"encoding/json"
	"net/http"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueRepoFilterUsesServiceAmbiguityRefusal(t *testing.T) {
	p := people(t)
	registerIssueUpstream(t, p, "mirror")
	const mirror = "mirror/mirror-team/widget"
	if _, err := p.state.RegisterRepository(t.Context(), stateport.Action{Actor: admin().Identity}, mirror); err != nil {
		t.Fatal(err)
	}
	p.f.c.Catalog = p.state
	p.f.restart(t)
	who := adminCaller()
	who.CredentialID = "fixture-credential"
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(who))
	reply := scopedHTTPRequest(server, http.MethodGet, "/api/issues?repo=widget", "")
	if reply.Code != http.StatusConflict {
		t.Fatalf("short name status %d: %s", reply.Code, reply.Body)
	}
	for _, body := range []string{reply.Body.String(), scopeMCPBody(t, scopedMCPRequest(server, "issue_list", `{"repo":"widget"}`))} {
		var problem struct{ Code, Reason, Remedy string }
		if err := json.Unmarshal([]byte(body), &problem); err != nil || problem.Code != "ambiguous" ||
			problem.Reason != "The selector matches several objects." || problem.Remedy != "Use the full canonical repository or run ID." {
			t.Fatalf("issue repo ambiguity: %s (%v)", body, err)
		}
	}
	if reply = scopedHTTPRequest(server, http.MethodGet, "/api/issues?repo="+mirror, ""); reply.Code != http.StatusOK {
		t.Fatalf("canonical repo status %d: %s", reply.Code, reply.Body)
	}
}
