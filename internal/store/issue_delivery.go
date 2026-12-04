package store

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/stateport"
)

// IssueDeliveries extracts promotion edges once and walks back from releases
// once per repository. Only an exact delivered target publication proves landing;
// a ref update's previous SHA is not ancestry evidence (it may be a force push).
func (s *Store) IssueDeliveries(ctx context.Context, branches []stateport.IssueBranch) (map[stateport.IssueBranch]string, error) {
	out := map[stateport.IssueBranch]string{}
	if len(branches) == 0 {
		return out, nil
	}
	if len(branches) > stateport.RunPageLimit {
		return nil, refuse(invalid, nil)
	}
	values, args := make([]string, len(branches)), make([]any, 0, len(branches)*3)
	for i, b := range branches {
		values[i] = "(?,?,?)"
		args = append(args, b.Repo, b.Ref, b.IssueID)
	}
	rows, err := s.readers.QueryContext(ctx, `WITH RECURSIVE wanted(repo,ref,issue) AS (VALUES `+strings.Join(values, ",")+`),`+issueDeliveryQuery, args...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var b stateport.IssueBranch
		var delivery string
		if err := rows.Scan(&b.Repo, &b.Ref, &b.IssueID, &delivery); err != nil {
			return nil, databaseError(err)
		}
		out[b] = delivery
	}
	return out, databaseError(rows.Err())
}

// Receipt order identifies the run that opened each CI failure episode, even
// after a passing run closed it. Manual reopen audit facts advance creation's
// floor. Source run order/time, not a delayed publication's time, fences old code.
const issueDeliveryQuery = `
receipts AS MATERIALIZED (
 SELECT issue_id,sequence,run_id,verdict,
 lag(verdict,1,'passed') OVER (PARTITION BY issue_id ORDER BY sequence) previous
 FROM issue_work_receipts WHERE issue_id IN (SELECT issue FROM wanted)
), openings AS MATERIALIZED (
 SELECT issue_id,max(sequence) sequence FROM receipts WHERE verdict<>'passed' AND previous='passed' GROUP BY issue_id
), reopens AS MATERIALIZED (
 SELECT resource_id,max(julianday(created_at)) at FROM audit
 WHERE resource_type='issue' AND action='issue.reopen'
 AND resource_id IN (SELECT CAST(issue AS TEXT) FROM wanted) GROUP BY resource_id,action
), floors AS MATERIALIZED (
 SELECT w.*,json_extract(i.value,'$.kind') kind,
 max(julianday(json_extract(i.value,'$.created_at')),coalesce((SELECT max(at) FROM reopens WHERE resource_id=CAST(w.issue AS TEXT)),0)) since,
 coalesce(opened.sequence,o.sequence,cr.sequence) sequence, json_extract(fr.summary,'$.commit_sha') sha
 FROM wanted w LEFT JOIN issues i ON i.id=w.issue AND i.repo=w.repo
 LEFT JOIN openings o ON o.issue_id=w.issue
 LEFT JOIN receipts receipt ON receipt.issue_id=w.issue AND receipt.sequence=o.sequence
 LEFT JOIN runs opened ON opened.id=json_extract(i.value,'$.ci_open_run_id')
 LEFT JOIN runs cr ON cr.id=json_extract(i.value,'$.ci_work_id')
 LEFT JOIN runs fr ON fr.id=coalesce(opened.id,receipt.run_id,cr.id)
), promoted AS MATERIALIZED (
 SELECT r.canonical repo,p.id,json_extract(p.value,'$.source_ref') ref,
 json_extract(p.value,'$.target_ref') target,json_extract(p.value,'$.result_sha') result,
 json_extract(p.value,'$.base_sha') base,json_extract(p.value,'$.source_sha') source,
 first.sequence,julianday(json_extract(first.summary,'$.created_at')) created
 FROM promotions p JOIN repositories r ON r.id=p.repo_id
 LEFT JOIN runs source ON source.id=json_extract(p.value,'$.source_run_id') AND source.repo_id=p.repo_id
 LEFT JOIN runs first ON first.sequence=(SELECT min(sequence) FROM runs
 WHERE repo_id=p.repo_id AND json_extract(summary,'$.commit_sha')=json_extract(p.value,'$.source_sha'))
 AND json_extract(source.summary,'$.commit_sha')=json_extract(p.value,'$.source_sha')
 WHERE p.status='passed' AND r.canonical IN (SELECT repo FROM wanted)
), delivered AS MATERIALIZED (
 SELECT r.canonical repo,json_extract(p.value,'$.promotion_id') promotion,
 json_extract(p.value,'$.ref') ref,json_extract(p.value,'$.commit_sha') commit_sha,
 json_extract(p.value,'$.object_sha') object_sha,json_extract(p.value,'$.release.commit_sha') release_sha
 FROM publications p JOIN repositories r ON r.id=p.repo_id
 WHERE p.status='delivered' AND r.canonical IN (SELECT repo FROM wanted)
), edges(repo,result,parent) AS MATERIALIZED (
 SELECT repo,result,base FROM promoted WHERE base<>''
 UNION SELECT repo,result,source FROM promoted WHERE source<>''
), released(repo,sha) AS (
 SELECT repo,release_sha FROM delivered WHERE release_sha IS NOT NULL AND release_sha<>''
 UNION
 SELECT e.repo,e.parent FROM released r JOIN edges e ON e.repo=r.repo AND e.result=r.sha
), landed AS MATERIALIZED (
 SELECT p.repo,p.ref,p.result,p.source,p.sequence,p.created FROM promoted p
 JOIN delivered d ON d.repo=p.repo AND d.promotion=p.id AND d.ref=p.target
 AND d.commit_sha=p.result AND d.object_sha=p.result
), eligible AS MATERIALIZED (
 SELECT f.repo,f.ref,f.issue,l.result FROM floors f JOIN landed l ON l.repo=f.repo AND l.ref=f.ref
 WHERE f.issue=0 OR CASE WHEN f.kind='ci' THEN l.sequence>f.sequence AND l.source IS NOT f.sha
 ELSE l.created>f.since END
)
SELECT w.repo,w.ref,w.issue,CASE
 WHEN EXISTS (SELECT 1 FROM eligible e JOIN released r ON r.repo=e.repo AND r.sha=e.result WHERE e.repo=w.repo AND e.ref=w.ref AND e.issue=w.issue) THEN 'released'
 WHEN EXISTS (SELECT 1 FROM eligible e WHERE e.repo=w.repo AND e.ref=w.ref AND e.issue=w.issue) THEN 'landed'
 ELSE 'none' END FROM wanted w`
