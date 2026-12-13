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
