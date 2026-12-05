package store

import (
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
)

func TestUnbranchedIssueScopeReadDoesNotAllocate(t *testing.T) {
	scope := upstreamIssueScope(stateport.IssueScope{Upstreams: []string{"origin"}})
	fact := issueFact{kind: "manual", repo: "origin/team/repo", upstream: "origin"}
	if got := testing.AllocsPerRun(100, func() {
		if fact.visibleBranch(scope) {
			t.Fatal("unbranched issue acquired delivery evidence")
		}
	}); got != 0 {
		t.Fatal("unbranched issue allocated delivery scope copies", got)
	}
}
