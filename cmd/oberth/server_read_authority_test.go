package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestServerReadCacheRechecksCurrentAuthority(t *testing.T) {
	t.Parallel()
	s, db, _, _ := serverReadFixture(t)
	svc := newServerBenchService(t, s, db)
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	args := apicontract.RunListArgs{Repo: []string{"origin/team/repo"}, Limit: 3}
	call, e := svc.PrepareRunList(t.Context(), caller, args)
	serverReadOK(t, e)
	before, e := call(t.Context())
	serverReadOK(t, e)
	if len(before.Runs) == 0 {
		t.Fatal("cache authority fixture is empty")
	}
	call, e = svc.PrepareRunList(t.Context(), caller, args)
	serverReadOK(t, e)
	_, e = db.ExecContext(t.Context(), `UPDATE keys SET scope='["hidden"]' WHERE fingerprint='bench'`)
	serverReadOK(t, e)
	result, e := call(t.Context())
	if e == nil || len(result.Runs) != 0 {
		t.Fatal("prepared cached page survived a scope change", e)
	}
	_, e = db.ExecContext(t.Context(), `UPDATE keys SET scope='["origin"]' WHERE fingerprint='bench'`)
	serverReadOK(t, e)
	call, e = svc.PrepareRunList(t.Context(), caller, args)
	serverReadOK(t, e)
	_, e = db.ExecContext(t.Context(), `UPDATE keys SET revoked=1,revoked_at='2026-11-16T12:00:00Z' WHERE fingerprint='bench'`)
	serverReadOK(t, e)
	result, e = call(t.Context())
	if e == nil || publicerr.Classify(e).Code() != publicerr.Forbidden || len(result.Runs) != 0 {
		t.Fatal("prepared cached page survived credential revocation", e)
	}
}

func serverReadOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
