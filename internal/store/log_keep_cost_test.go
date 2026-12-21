package store

import (
	"testing"
)

// Two thousand promotions plus two branch deliveries each is a few weeks of a
// busy installation. Run views read this set, so it must stay one grouped pass.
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
