package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/service/contracttest"
)

// A linked repository rests at 1. Agent branches grow the count; promotion and
// pruning finish the SDLC at 1 again. An empty mirror is a fault.
func TestRepoListCountsEveryBranchRESTAndMCP(t *testing.T) {
	f := setup(t)
	server := serviceHTTPServer(t, f, apifake.NewAuth(apicontract.Caller{Actor: caller(), CredentialID: "credential"}))
	for _, tc := range []struct {
		name string
		refs []gitport.Ref
		want int
	}{
		{"linked resting state", []gitport.Ref{{Name: "refs/heads/main"}}, 1},
		{"agents push two work branches", []gitport.Ref{{Name: "refs/heads/main"}, {Name: "refs/heads/one"}, {Name: "refs/heads/two"}, {Name: "refs/tags/v1"}, {Name: "refs/oberth/retained"}}, 3},
		{"finished SDLC promoted and pruned", []gitport.Ref{{Name: "refs/heads/main"}, {Name: "refs/tags/v1"}}, 1},
		{"empty mirror is a fault", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.git.Refs = tc.refs
			rest := scopedHTTPRequest(server, "GET", "/api/repos", "")
			mcp := scopedMCPRequest(server, "repo_list", `{}`)
			if rest.Code != 200 || mcp.Code != 200 {
				t.Fatal(rest.Code, rest.Body.String(), mcp.Code, mcp.Body.String())
			}
			for _, body := range []string{rest.Body.String(), scopeMCPBody(t, mcp)} {
				var page apicontract.RepoPage
				if err := json.Unmarshal([]byte(body), &page); err != nil || len(page.Repositories) != 1 {
					t.Fatal(body, err)
				}
				r := page.Repositories[0]
				if r.Repo != repository || r.DefaultBranch != "refs/heads/main" || r.BranchCount == nil || *r.BranchCount != tc.want {
					t.Fatalf("branch count want %d: %s", tc.want, body)
				}
			}
		})
	}
}

func TestRepoListUnreadableMirrorKeepsCountUnknown(t *testing.T) {
	f := setup(t)
	f.c.Git = contracttest.GitFuncs{ListRefsFunc: func(context.Context, string) ([]gitport.Ref, error) {
		return nil, errors.New("mirror unavailable")
	}}
	f.restart(t)
	rows, err := f.s.Repos(t.Context(), caller())
	if err != nil || len(rows) != 1 || rows[0].DefaultBranch != "refs/heads/main" || rows[0].BranchCount != nil {
		t.Fatal("unreadable mirror invented a count", rows, err)
	}
}
