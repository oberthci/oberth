package store

// Liveness follows accepted receive order, including a deletion whose upstream
// publication is pending. A later received push makes that reference live again.
func currentRefPredicate(table string) string {
	return ` AND NOT EXISTS (SELECT 1 FROM receive_heads ref_head WHERE ref_head.repo_id=` + table + `.repo_id AND ref_head.ref=` + table + `.ref AND ref_head.deleted=1)
 AND NOT EXISTS (SELECT 1 FROM runs newer WHERE newer.repo_id=` + table + `.repo_id AND newer.ref=` + table + `.ref AND newer.sequence>` + table + `.sequence)`
}
