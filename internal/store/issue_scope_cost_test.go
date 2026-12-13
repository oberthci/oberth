package store

import (
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
)

func TestRepositoryIssueDeliveryScopeReadDoesNotAllocate(t *testing.T) {
	scope := upstreamIssueScope(stateport.IssueScope{Upstreams: []string{"origin"}})
	fact := issueFact{kind: "manual", repo: "origin/team/repo", upstream: "origin"}
	if got := testing.AllocsPerRun(100, func() {
		if !fact.visibleDelivery(scope) {
			t.Fatal("repository issue lost delivery scope")
		}
	}); got != 0 {
		t.Fatal("unbranched issue allocated delivery scope copies", got)
	}
}

func TestRepositoryDeliveryScopeRequiresIssueAndCode(t *testing.T) {
	for _, tc := range []struct {
		name, upstream, repo string
		scope                stateport.IssueScope
		want                 bool
	}{
		{"same upstream", "origin", "origin/team/repo", stateport.IssueScope{Upstreams: []string{"origin"}}, true},
		{"hidden issue", "other", "origin/team/repo", stateport.IssueScope{Upstreams: []string{"origin"}}, false},
		{"hidden code", "origin", "other/team/repo", stateport.IssueScope{Upstreams: []string{"origin"}}, false},
		{"both visible", "origin", "other/team/repo", stateport.IssueScope{Upstreams: []string{"origin", "other"}}, true},
		{"exact repository", "origin", "origin/team/repo", stateport.IssueScope{Upstreams: []string{"origin/team/repo"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fact := issueFact{kind: "manual", repo: tc.repo, upstream: tc.upstream}
			if got := fact.visibleDelivery(upstreamIssueScope(tc.scope)); got != tc.want {
				t.Fatalf("visible=%t want=%t", got, tc.want)
			}
		})
	}
}
