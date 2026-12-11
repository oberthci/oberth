package main

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
)

// Measure a 200-run terminal page through authorization, SQLite projection and
// JSON encoding, with the existing 5000-run retained-history fixture.
func BenchmarkRunListPerf200(b *testing.B) {
	s, db, _, _ := serverReadFixture(b)
	_, err := db.ExecContext(b.Context(), `INSERT INTO payloads(digest,value) VALUES('perf-export','{"default_branch":{"ref":"refs/heads/main"}}')`)
	if err != nil {
		b.Fatal(err)
	}
	_, err = db.ExecContext(b.Context(), `UPDATE runs SET ref='refs/heads/topic',status='passed',origin='{"actor":"worker","trigger":"branch"}',
 summary=json_set(summary,'$.ref','refs/heads/topic','$.status','passed','$.object_sha',?,'$.commit_sha',?),
 admission=json_set(admission,'$.source_bindings',json('[{"descriptor":{"kind":"main"},"export":{"$payload":"perf-export"}}]'))
 WHERE sequence>(SELECT max(sequence)-200 FROM runs)`, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err != nil {
		b.Fatal(err)
	}
	svc := newServerBenchService(b, s, db)
	who := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	call, err := svc.PrepareRunList(b.Context(), who, apicontract.RunListArgs{Limit: 200})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		page, err := call(b.Context())
		if err != nil || len(page.Runs) != 200 {
			b.Fatal(len(page.Runs), err)
		}
		if _, err := json.Marshal(page); err != nil {
			b.Fatal(err)
		}
	}
}
