package store

import (
	"strings"

	"github.com/oberthci/oberth/internal/stateport"
)

// Deletion receipts survive terminal runs. A later received push revives the
// branch, including a push that did not create a run. Receipt row order, not
// timestamps or publication settlement, determines the current receive state.
const deletedBranches = `WITH deleted_branches AS MATERIALIZED (
 SELECT d.repo_id,d.ref FROM (
  SELECT receives.repo_id,json_extract(value,'$.Request.ref') AS ref,max(receives.rowid) AS receipt
  FROM receives JOIN repositories ON repositories.id=receives.repo_id CROSS JOIN json_each(receives.binding,'$.Deletions')
  WHERE %SCOPE%
  GROUP BY receives.repo_id,json_extract(value,'$.Request.ref')
 ) AS d WHERE NOT EXISTS (
  SELECT 1 FROM receives,json_each(receives.binding,'$.Received')
  WHERE receives.rowid>d.receipt AND receives.repo_id=d.repo_id
   AND json_extract(value,'$.ref')=d.ref AND json_extract(value,'$.object_sha')<>''
 )) `

func currentBranchQuery(query string, args []any, f stateport.RunFilter) (string, []any) {
	if f.CurrentBranches {
		scope, scopeArgs := scopePredicate("repositories.canonical", f.Repositories)
		prefix := strings.Replace(deletedBranches, "%SCOPE%", scope, 1)
		args = append(scopeArgs, args...)
		if strings.HasPrefix(query, "WITH ") {
			return strings.TrimSuffix(prefix, " ") + ", " + strings.TrimPrefix(query, "WITH "), args
		}
		return prefix + query, args
	}
	return query, args
}

const currentBranchPredicate = ` AND runs.ref GLOB 'refs/heads/*'
 AND NOT EXISTS (SELECT 1 FROM deleted_branches d WHERE d.repo_id=runs.repo_id AND d.ref=runs.ref)
 AND NOT EXISTS (SELECT 1 FROM runs newer WHERE newer.repo_id=runs.repo_id AND newer.ref=runs.ref AND newer.sequence>runs.sequence)`
