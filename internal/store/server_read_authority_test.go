package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestServerReadCacheRechecksCurrentAuthority(t *testing.T) {
	s, _ := assistFixture(t)
	svc := newServerBenchService(t, s)
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	args := apicontract.RunListArgs{Repo: "origin/team/repo", Limit: 3}
	call, e := svc.PrepareRunList(t.Context(), caller, args)
	requireOK(t, e)
	before, e := call(t.Context())
	requireOK(t, e)
	if len(before.Runs) == 0 {
		t.Fatal("cache authority fixture is empty")
	}
	call, e = svc.PrepareRunList(t.Context(), caller, args)
	requireOK(t, e)
	_, e = s.writer.ExecContext(t.Context(), `UPDATE keys SET scope='["hidden"]' WHERE fingerprint='bench'`)
	requireOK(t, e)
	result, e := call(t.Context())
	if e == nil || len(result.Runs) != 0 {
		t.Fatal("prepared cached page survived a scope change", e)
	}
	_, e = s.writer.ExecContext(t.Context(), `UPDATE keys SET scope='["origin"]' WHERE fingerprint='bench'`)
	requireOK(t, e)
	call, e = svc.PrepareRunList(t.Context(), caller, args)
	requireOK(t, e)
	_, e = s.writer.ExecContext(t.Context(), `UPDATE keys SET revoked=1,revoked_at='2026-11-16T12:00:00Z' WHERE fingerprint='bench'`)
	requireOK(t, e)
	result, e = call(t.Context())
	if e == nil || publicerr.Classify(e).Code() != publicerr.Forbidden || len(result.Runs) != 0 {
		t.Fatal("prepared cached page survived credential revocation", e)
	}
}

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
