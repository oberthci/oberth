package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunRowsNextUsesCurrentSibling(t *testing.T) {
	s, db, _, _ := serverReadFixture(t)
	exec := func(q string, args ...any) { _, err := db.ExecContext(t.Context(), q, args...); serverReadOK(t, err) }
	id := fmt.Sprintf("%032x", 5000)
	exec(`INSERT INTO payloads(digest,value) VALUES('next-export','{"default_branch":{"ref":"refs/heads/main"}}')`)
	exec(`UPDATE runs SET status='failed',ref='refs/heads/freshness',summary=json_set(summary,'$.status','failed','$.commit_sha','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','$.ref','refs/heads/freshness','$.failure',json(?)),admission=json_set(admission,'$.source_bindings',json('[{"descriptor":{"kind":"main"},"export":{"$payload":"next-export"}}]')) WHERE id=?`, serverReadEncode(stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "build"}), id)
	svc := newServerBenchService(t, s, db)
	who := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	call, err := svc.PrepareRunList(t.Context(), who, apicontract.RunListArgs{Status: "failed", Limit: 100})
	serverReadOK(t, err)
	before, err := call(t.Context())
	serverReadOK(t, err)
	if len(before.Runs) != 1 || before.Runs[0].ID != id || nextStepText(before.Runs[0].Next) != "oberth log "+id {
		t.Fatal(before)
	}
	newer := strings.Repeat("f", 32)
	exec(`INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending)
 SELECT ?,repo_id,ref,'passed',release,origin,json_set(summary,'$.id',?,'$.status','passed'),admission,1,1,0 FROM runs WHERE id=?`, newer, newer, id)
	after, err := call(t.Context())
	serverReadOK(t, err)
	if len(after.Runs) != 1 || after.Runs[0].ID != id || nextStepText(after.Runs[0].Next) != "oberth run get "+newer+" # newer run" {
		t.Fatal("next advice retained a sibling selection", after)
	}
	// The same prepared call must still resolve current authority after warming
	// both the durable row and sibling selectors.
	exec(`UPDATE keys SET scope='["hidden"]' WHERE fingerprint='bench'`)
	if got, err := call(t.Context()); err != nil || len(got.Runs) != 0 {
		t.Fatal("current scope not applied", got, err)
	}
}
