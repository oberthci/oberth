package service_test

import (
	"fmt"
	"strings"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
)

func TestPushIssueRefusalsHideExistence(t *testing.T) {
	p, c, v := pushClaimFixture(t, "foreign")
	c.CredentialID = "review"
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(c))
	for _, tool := range []string{"issue_get", "issue_append"} {
		responses := []string{}
		for _, id := range []int64{v.ID, v.ID + 10000} {
			args := fmt.Sprintf(`{"id":%d}`, id)
			if tool == "issue_append" {
				args = fmt.Sprintf(`{"id":%d,"text":"progress"}`, id)
			}
			body := scopeMCPBody(t, scopedMCPRequest(server, tool, args))
			responses = append(responses, strings.ReplaceAll(body, fmt.Sprint(id), "<id>"))
		}
		if responses[0] != responses[1] {
			t.Errorf("%s distinguishes foreign from absent: %s vs %s", tool, responses[0], responses[1])
		}
	}
	foreign := scopedHTTPRequest(server, "GET", fmt.Sprintf("/api/issues/%d", v.ID), "")
	missing := scopedHTTPRequest(server, "GET", fmt.Sprintf("/api/issues/%d", v.ID+10000), "")
	if foreign.Code != missing.Code {
		t.Errorf("HTTP distinguishes foreign=%d absent=%d", foreign.Code, missing.Code)
	}
}
