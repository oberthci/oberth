package store

import (
	"cmp"
	"maps"
	"testing"
	"time"
)

func TestProofLogProtectionOneRunMatchesSet(t *testing.T) {
	t.Parallel()
	s, ids := proofReadStore(t, 19)
	now := s.options.Clock().UTC()
	compared := 0
	for _, back := range []time.Duration{0, 36 * time.Hour, 5 * 24 * time.Hour, 11 * 24 * time.Hour, 20 * 24 * time.Hour} {
		s.options.Clock = func() time.Time { return now.Add(-back) }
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
		current := map[string]string{}
		rows, err = s.readers.QueryContext(t.Context(), `SELECT id,max(reason) FROM (`+proofLogProtectionSQL+`) GROUP BY id`, s.proofLogCutoffs()...)
		requireOK(t, err)
		for rows.Next() {
			var id, reason string
			requireOK(t, rows.Scan(&id, &reason))
			current[id] = reason
		}
		requireOK(t, rows.Err())
		requireOK(t, rows.Close())
		if !maps.Equal(current, want) {
			t.Fatalf("back %s: set readers changed", back)
		}
		// Judge every original run/clock pair through the changed one-run SQL.
		// Batching avoids repeating unrelated Go run decoding 8750 times.
		rows, err = s.readers.QueryContext(t.Context(), `SELECT me.id,coalesce(nullif((`+oneRunProofLogProtectionSQL+`),''),?3) FROM runs me ORDER BY sequence`, append(s.proofLogCutoffs(), archiveEligibilityUnknown)...)
		requireOK(t, err)
		for rows.Next() {
			var id, got string
			requireOK(t, rows.Scan(&id, &got))
			reason := cmp.Or(want[id], archiveEligibilityUnknown)
			if got != reason {
				t.Fatalf("back %s run %s: one-run %q, set %q", back, id, got, reason)
			}
			compared++
		}
		requireOK(t, rows.Err())
		requireOK(t, rows.Close())
		// The real API still covers each result kind and the large summaries
		// at every clock. Other LogProtection wrapper paths have their own pins.
		for _, id := range []string{ids.oldMain, ids.branchHead, ids.promotedSource, proofReadSHA("run", 1)[:32]} {
			got, err := s.LogProtection(t.Context(), id)
			requireOK(t, err)
			reason := cmp.Or(want[id], archiveEligibilityUnknown)
			if got != reason {
				t.Fatalf("back %s API run %s: %q != %q", back, id, got, reason)
			}
		}

	}
	t.Logf("%d one-run answers equal frozen set at five clock positions", compared)
}

func TestLogProtectionWorkIgnoresOtherDeliveries(t *testing.T) {
	t.Parallel()
	s, ids := proofReadStore(t, 19)
	measure := func() []int {
		var work []int
		for _, id := range []string{ids.oldMain, ids.branchHead, ids.promotedSource} {
			args := append(s.proofLogCutoffs(), id, archiveEligibilityUnknown)
			_, _, steps := holdSQLWork(t, s, logProtectionSQL, args)
			work = append(work, steps)
		}
		return work
	}
	before := measure()
	_, err := s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<6000)
 INSERT INTO publications(id,repo_id,run_id,status,value)
 SELECT printf('unrelated-%d',i),1,NULL,'delivered',json_object('ref','refs/heads/another','object_sha','another','updated_at','2026-01-01T00:00:00Z') FROM n`)
	requireOK(t, err)
	after := measure()
	t.Logf("LogProtection VM steps before=%v after=%v", before, after)
	for i := range before {
		if after[i] > before[i]+100 {
			t.Fatalf("one-run work grew with unrelated deliveries: %v -> %v", before, after)
		}
	}
}

func TestProofLogsEvictedOnlyChecksTrimmedRuns(t *testing.T) {
	t.Parallel()
	s, ids := proofReadStore(t, 19)
	got, err := s.ProofLogsEvicted(t.Context())
	requireOK(t, err)
	if got {
		t.Fatal("no trimmed runs")
	}
	_, _, steps := holdSQLWork(t, s, proofLogsEvictedSQL, s.proofLogCutoffs())
	t.Logf("status with no trimmed runs: %d VM steps", steps)
	// A scan of the run trim flags is allowed without a schema step; decoding
	// every branch's proof history is not.
	if steps > 1750*5+100 {
		t.Fatalf("status computes untrimmed proofs: %d VM steps", steps)
	}
	for _, id := range []string{ids.oldMain, ids.branchHead, ids.promotedSource} {
		_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET archive_trimmed=(id=?)`, id)
		requireOK(t, err)
		var want bool
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT EXISTS(SELECT 1 FROM (`+frozenProofProtectionSQL+`) WHERE id=?)`, append(s.proofLogCutoffs(), id)...).Scan(&want))
		got, err = s.ProofLogsEvicted(t.Context())
		requireOK(t, err)
		if got != want {
			t.Fatalf("trimmed %s: got %v want %v", id, got, want)
		}
	}
}

// An installation over its log budget trims every run but the newest few. The
// status read must not ask the one-run question of every trimmed run.
func TestProofLogsEvictedOverBudgetAsksOnlyCandidates(t *testing.T) {
	t.Parallel()
	s, _ := proofReadStore(t, 19)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET archive_trimmed=(sequence<=(SELECT max(sequence)-300 FROM runs))`)
	requireOK(t, err)
	now := s.options.Clock().UTC()
	for _, back := range []time.Duration{0, 36 * time.Hour, 5 * 24 * time.Hour, 11 * 24 * time.Hour, 20 * 24 * time.Hour} {
		s.options.Clock = func() time.Time { return now.Add(-back) }
		var want bool
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT EXISTS(SELECT 1 FROM runs r JOIN (`+frozenProofProtectionSQL+`) p ON p.id=r.id WHERE r.archive_trimmed=1)`, s.proofLogCutoffs()...).Scan(&want))
		got, err := s.ProofLogsEvicted(t.Context())
		requireOK(t, err)
		if got != want {
			t.Fatalf("back %s: got %v want %v", back, got, want)
		}
	}
	// Without an evicted proof the statement cannot stop early: every trimmed run is decided.
	s.options.Clock = func() time.Time { return now }
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET archive_trimmed=0 WHERE id IN (SELECT id FROM (`+frozenProofProtectionSQL+`))`, s.proofLogCutoffs()...)
	requireOK(t, err)
	got, err := s.ProofLogsEvicted(t.Context())
	requireOK(t, err)
	_, _, steps := holdSQLWork(t, s, proofLogsEvictedSQL, s.proofLogCutoffs())
	t.Logf("%d VM steps for 1750 runs, most trimmed, evicted=%v", steps, got)
	if got || steps > 1750*50 {
		t.Fatalf("status asks every trimmed run: %d VM steps, evicted=%v", steps, got)
	}
}

func TestProofLogProtectionWalksPromotionsOnce(t *testing.T) {
	t.Parallel()
	s, ids := proofReadStore(t, 19)
	_, err := s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<2000)
 INSERT INTO promotions(id,repo_id,revision,status,caller,value)
 SELECT printf('unrelated-%d',i),1,1,'passed','{}',json_object('source_run_id',printf('other-%d',i)) FROM n`)
	requireOK(t, err)
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM promotions`).Scan(&count))
	_, examined, steps := holdSQLWork(t, s, logProtectionSQL, append(s.proofLogCutoffs(), ids.oldMain, archiveEligibilityUnknown))
	t.Logf("%d promotions: %d fullscan steps, %d VM steps", count, examined, steps)
	if examined > count+10 {
		t.Fatalf("more than one promotions walk: %d for %d promotions", examined, count)
	}
}

const frozenProofProtectionSQL = `WITH delivered AS (
 SELECT repo_id, run_id, value, json_extract(value,'$.ref') AS ref,
 json_extract(value,'$.object_sha') AS object, rtrim(json_extract(value,'$.updated_at'),'Z') AS at
 FROM publications WHERE status='delivered'
), landed AS (
 SELECT d.repo_id, d.run_id, d.ref, d.object, p.value AS promotion
 FROM delivered d JOIN promotions p ON p.repo_id=d.repo_id
 AND p.id=json_extract(d.value,'$.promotion_id')
 WHERE p.status='passed' AND d.ref=json_extract(p.value,'$.target_ref')
 AND d.object=json_extract(p.value,'$.result_sha')
 AND json_extract(d.value,'$.commit_sha')=json_extract(p.value,'$.result_sha')
), tenures AS (
 SELECT repo_id, ref, object, max(at) AS head_at FROM delivered GROUP BY repo_id, ref, object
), replaced AS (
 SELECT repo_id, ref, max(at) AS last_at FROM delivered WHERE at<=? GROUP BY repo_id, ref
), kept AS (
 SELECT l.* FROM landed l JOIN tenures t ON t.repo_id=l.repo_id AND t.ref=l.ref AND t.object=l.object
 LEFT JOIN replaced x ON x.repo_id=l.repo_id AND x.ref=l.ref
 WHERE x.last_at IS NULL OR x.last_at<=t.head_at
)
SELECT run_id AS id,'promoted proof protects logs' AS reason FROM kept WHERE run_id IS NOT NULL
UNION SELECT json_extract(promotion,'$.source_run_id'),'promoted proof protects logs' FROM kept
 WHERE coalesce(json_extract(promotion,'$.source_run_id'),'')<>''
UNION SELECT r.id,'branch review protects logs' FROM runs r JOIN receive_heads h
 ON h.repo_id=r.repo_id AND h.ref=r.ref AND h.deleted=0
 AND h.object_sha=json_extract(r.summary,'$.object_sha')
 WHERE r.status='passed' AND r.ref LIKE 'refs/heads/%'
 AND coalesce(json_extract(r.origin,'$.assisted'),0)=0
 AND coalesce(json_extract(r.origin,'$.hold_excluded'),0)=0
 AND coalesce(json_extract(r.origin,'$.resumed_from'),'')=''
 AND rtrim(json_extract(r.summary,'$.finished_at'),'Z')>?
 AND NOT EXISTS(SELECT 1 FROM landed l WHERE l.repo_id=r.repo_id
 AND (l.run_id=r.id OR json_extract(l.promotion,'$.source_run_id')=r.id))`
