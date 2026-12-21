package store

import (
	"testing"
	"time"
)

// Two thousand promotions plus two branch deliveries each is a few weeks of a
// busy installation. Retention and storage preview need one grouped pass.
func TestProofLogProtectionLinearInDeliveries(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "cost-seed")
	_, err := s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<2000)
 INSERT INTO promotions(id,repo_id,revision,status,caller,value) SELECT printf('p%04d',i),?,1,'passed','{}',
 json_object('id',printf('p%04d',i),'source_run_id',printf('source-%04d',i),'target_ref','refs/heads/main','result_sha',printf('%040d',i)) FROM n`, r.RepositoryID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<6000)
 INSERT INTO publications(id,repo_id,run_id,status,value) SELECT printf('d%04d',i),?,NULL,'delivered',
 CASE WHEN i<=2000 THEN json_object('promotion_id',printf('p%04d',i),'ref','refs/heads/main','object_sha',printf('%040d',i),'commit_sha',printf('%040d',i),'updated_at',strftime('%Y-%m-%dT%H:%M:%SZ','2026-01-01','+'||i||' minutes'))
 ELSE json_object('ref',printf('refs/heads/topic-%04d',i),'object_sha',printf('%040d',i),'updated_at',strftime('%Y-%m-%dT%H:%M:%SZ','2026-01-01','+'||i||' minutes')) END FROM n`, r.RepositoryID)
	requireOK(t, err)
	rows, _, steps := holdSQLWork(t, s, `SELECT id FROM (`+proofLogProtectionSQL+`)`, s.proofLogCutoffs())
	t.Logf("returned=%d VM steps=%d", rows, steps)
	// Only the head promotion's source run stays; the other 1999 were replaced long ago.
	if rows != 1 {
		t.Fatal("protected proofs", rows)
	}
	if steps > 3_000_000 {
		t.Fatal("proof protection rescans deliveries per promotion", steps)
	}
}

func TestProofLogReadsIgnoreUnrelatedPromotions(t *testing.T) {
	s := testStore(t)
	ids := proofReadProofSeed(t, s, 1750, 604)
	// No evicted proof: force status to decide every candidate.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET archive_trimmed=1 WHERE id NOT IN (SELECT id FROM (`+frozenProofProtectionSQL+`))`, s.proofLogCutoffs()...)
	requireOK(t, err)
	measure := func() []int {
		var work []int
		for _, id := range []string{ids.oldMain, ids.branchHead, ids.promotedSource} {
			_, _, steps := holdSQLWork(t, s, logProtectionSQL, append(s.proofLogCutoffs(), id, archiveEligibilityUnknown))
			work = append(work, steps)
		}
		_, _, steps := holdSQLWork(t, s, proofLogsEvictedSQL, s.proofLogCutoffs())
		return append(work, steps)
	}
	before := measure()
	_, err = s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<2000)
 INSERT INTO promotions(id,repo_id,revision,status,caller,value)
 SELECT printf('cost-promotion-%d',i),1,1,'passed','{}',json_object('source_run_id',printf('absent-%d',i)) FROM n`)
	requireOK(t, err)
	after := measure()
	t.Logf("run/status VM steps before=%v after=%v", before, after)
	for i := range before {
		if after[i] > before[i]+500 {
			t.Errorf("read %d walks unrelated promotions: %d -> %d", i, before[i], after[i])
		}
	}
}

func TestProofLogProtectionIgnoresSameBranchHistory(t *testing.T) {
	s := testStore(t)
	ids := proofReadProofSeed(t, s, 1750, 604)
	query := logProtectionSQL
	args := append(s.proofLogCutoffs(), ids.promotedSource, archiveEligibilityUnknown)
	beforeRows, _, before := holdSQLWork(t, s, query, args)
	want, err := s.LogProtection(t.Context(), ids.promotedSource)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<6000)
 INSERT INTO publications(id,repo_id,run_id,status,value)
 SELECT printf('cost-delivery-%d',i),r.repo_id,NULL,'delivered',json_object('ref','refs/heads/main','object_sha',json_extract(p.value,'$.result_sha'),'updated_at','2026-01-01T00:00:00Z')
 FROM n CROSS JOIN runs r JOIN promotions p ON p.repo_id=r.repo_id AND json_extract(p.value,'$.source_run_id')=r.id WHERE r.id=?`, ids.promotedSource)
	requireOK(t, err)
	afterRows, _, after := holdSQLWork(t, s, query, args)
	got, err := s.LogProtection(t.Context(), ids.promotedSource)
	requireOK(t, err)
	t.Logf("same-branch history VM steps: %d -> %d", before, after)
	if beforeRows != 1 || afterRows != 1 || want != got || after > before+100 {
		t.Fatalf("same-branch history changed answer/work: %q -> %q, %d -> %d", want, got, before, after)
	}
	// Newer replacements must also avoid walking back through the ref to find
	// the old object's last tenure. The frozen set decides the changed answer.
	_, err = s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<6000)
 INSERT INTO publications(id,repo_id,status,value)
 SELECT printf('replacement-%d',i),r.repo_id,'delivered',json_object('ref','refs/heads/main','object_sha','replacement','updated_at',?)
 FROM n CROSS JOIN runs r WHERE r.id=?`, s.options.Clock().UTC().Add(-8*24*time.Hour).Format(time.RFC3339Nano), ids.promotedSource)
	requireOK(t, err)
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT coalesce((SELECT max(reason) FROM (`+frozenProofProtectionSQL+`) WHERE id=?),?)`, args...).Scan(&want))
	got, err = s.LogProtection(t.Context(), ids.promotedSource)
	requireOK(t, err)
	_, _, after = holdSQLWork(t, s, query, args)
	t.Logf("newer same-branch replacements: %d VM steps", after)
	if got != want || after > before+100 {
		t.Fatalf("replacement history changed answer/work: got %q want %q; %d -> %d", got, want, before, after)
	}
}

func TestProofLogsEvictedIgnoresUntrimmedHistory(t *testing.T) {
	for _, runs := range []int{1750, 7000} {
		s := testStore(t)
		proofReadProofSeed(t, s, runs, 604)
		_, _, steps := holdSQLWork(t, s, proofLogsEvictedSQL, s.proofLogCutoffs())
		t.Logf("%d untrimmed runs: %d VM steps", runs, steps)
		if steps > 1000 {
			t.Fatalf("status scans every run's trim flag: %d", steps)
		}
	}
}
