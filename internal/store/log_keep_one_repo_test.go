package store

import (
	"testing"
	"time"
)

func TestProofLogReadsOneRepositoryGrowth(t *testing.T) {
	t.Parallel()
	s, ids := proofReadOneRepository(t, 40)
	subjects := []string{ids.oldMain, ids.branchHead, ids.promotedSource}
	measure := func() []int {
		want := map[string]string{}
		rows, err := s.readers.QueryContext(t.Context(), `SELECT id,max(reason) FROM (`+frozenProofProtectionSQL+`) GROUP BY id`, s.proofLogCutoffs()...)
		requireOK(t, err)
		for rows.Next() {
			var id, reason string
			requireOK(t, rows.Scan(&id, &reason))
			want[id] = reason
		}
		requireOK(t, rows.Err())
		requireOK(t, rows.Close())
		var work []int
		for _, id := range subjects {
			args := append(s.proofLogCutoffs(), id, archiveEligibilityUnknown)
			_, _, steps := holdSQLWork(t, s, logProtectionSQL, args)
			work = append(work, steps)
			reason := want[id]
			if reason == "" {
				reason = archiveEligibilityUnknown
			}
			got, err := s.LogProtection(t.Context(), id)
			requireOK(t, err)
			if got != reason {
				t.Fatalf("one-repository answer: %q != %q", got, reason)
			}
		}
		return work
	}
	before := measure()
	proofReadAddPromotions(t, s, 400)
	after := measure()
	t.Logf("one repository, 40 -> 400 real promotion sources: VM steps %v -> %v", before, after)
	for i := range before {
		if after[i] > before[i]+200 {
			t.Errorf("read %d grows with other promotion sources: %d -> %d", i, before[i], after[i])
		}
	}
	proofReadAddPromotions(t, s, 630)
	proofReadOverBudget(t, s)
	evicted, err := s.ProofLogsEvicted(t.Context())
	requireOK(t, err)
	_, _, steps := holdSQLWork(t, s, proofLogsEvictedSQL, s.proofLogCutoffs())
	t.Logf("630 promotions, over budget: evicted=%v, %d VM steps", evicted, steps)
	if evicted || steps > 190000 {
		t.Fatalf("status does not bound promotion source reads: evicted=%v, steps=%d", evicted, steps)
	}
}

// Diagnostic benchmark: the external gate checks ns/op < 10 ms; Go tests pin
// deterministic work instead of a wall-clock assertion. All 1750 rows retain
// the production-sized summary in this status measurement.
func BenchmarkProofLogsEvictedOneRepository(b *testing.B) {
	s, _ := proofReadOneRepository(b, 630)
	_, err := s.writer.ExecContext(b.Context(), `UPDATE runs SET summary=json_set(summary,'$.steps',json(?))`, proofReadSteps(1100))
	if err != nil {
		b.Fatal(err)
	}
	proofReadOverBudget(b, s)
	for b.Loop() {
		got, err := s.ProofLogsEvicted(b.Context())
		if err != nil || got {
			b.Fatal("status answer", got, err)
		}
	}
}

func proofReadOverBudget(t testing.TB, s *Store) {
	t.Helper()
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO publications(id,repo_id,status,value)
 VALUES('one-repo-replacement',1,'delivered',json_object('ref','refs/heads/main','object_sha','replacement','updated_at',?))`, s.options.Clock().UTC().Add(-8*24*time.Hour).Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET archive_trimmed=1`)
	if err != nil {
		t.Fatal(err)
	}
	// The status query must decide every evicted candidate without an early hit.
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET archive_trimmed=0 WHERE id IN (SELECT id FROM (`+proofLogProtectionSQL+`))`, s.proofLogCutoffs()...)
	if err != nil {
		t.Fatal(err)
	}
}
