package store

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/stateport"
)

// IssueDeliveries reads a whole page's branches in one statement. Only a
// delivered target publication proves landing. Promotion bases/results prove
// containment in later releases; a ref update's previous SHA does not (it
// could have been a force push). No live Git access or durable stamp is needed.
func (s *Store) IssueDeliveries(ctx context.Context, branches []stateport.IssueBranch) (map[stateport.IssueBranch]string, error) {
	out := map[stateport.IssueBranch]string{}
	if len(branches) == 0 {
		return out, nil
	}
	if len(branches) > stateport.RunPageLimit {
		return nil, refuse(invalid, nil)
	}
	values, args := make([]string, len(branches)), make([]any, 0, len(branches)*2)
	for i, b := range branches {
		values[i] = "(?,?)"
		args = append(args, b.Repo, b.Ref)
	}
	query := `WITH RECURSIVE wanted(repo,ref) AS (VALUES ` + strings.Join(values, ",") + `),
promoted AS MATERIALIZED (
 SELECT r.canonical repo,p.value FROM promotions p JOIN repositories r ON r.id=p.repo_id
 WHERE p.status='passed' AND r.canonical IN (SELECT repo FROM wanted)
), delivered AS MATERIALIZED (
 SELECT r.canonical repo,p.value FROM publications p JOIN repositories r ON r.id=p.repo_id
 WHERE p.status='delivered' AND r.canonical IN (SELECT repo FROM wanted)
), landed(repo,ref,sha) AS (
 SELECT w.repo,w.ref,json_extract(p.value,'$.result_sha') FROM wanted w
 JOIN promoted p ON p.repo=w.repo AND json_extract(p.value,'$.source_ref')=w.ref
 JOIN delivered d ON d.repo=p.repo AND json_extract(d.value,'$.promotion_id')=json_extract(p.value,'$.id')
 AND json_extract(d.value,'$.ref')=json_extract(p.value,'$.target_ref')
 AND json_extract(d.value,'$.commit_sha')=json_extract(p.value,'$.result_sha')
 AND json_extract(d.value,'$.object_sha')=json_extract(p.value,'$.result_sha')
), contained(repo,ref,sha) AS (
 SELECT * FROM landed
 UNION
 SELECT c.repo,c.ref,json_extract(p.value,'$.result_sha') FROM contained c JOIN promoted p
 ON p.repo=c.repo AND (json_extract(p.value,'$.base_sha')=c.sha OR json_extract(p.value,'$.source_sha')=c.sha)
)
SELECT w.repo,w.ref,CASE
 WHEN EXISTS (SELECT 1 FROM contained c JOIN delivered d ON d.repo=c.repo
 AND json_extract(d.value,'$.release.commit_sha')=c.sha WHERE c.repo=w.repo AND c.ref=w.ref) THEN 'released'
 WHEN EXISTS (SELECT 1 FROM landed l WHERE l.repo=w.repo AND l.ref=w.ref) THEN 'landed'
 ELSE 'none' END FROM wanted w`
	rows, err := s.readers.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var b stateport.IssueBranch
		var delivery string
		if err := rows.Scan(&b.Repo, &b.Ref, &delivery); err != nil {
			return nil, databaseError(err)
		}
		out[b] = delivery
	}
	return out, databaseError(rows.Err())
}
