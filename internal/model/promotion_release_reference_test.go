package model

import "slices"

// Plain pre-optimization implementation, kept only as the test oracle.
func referenceReleaseIssues(promotions []Promotion, parents map[issueDeliveryCommit][]issueDeliveryCommit, head issueDeliveryCommit) map[string][]int64 {
	seen := referenceReleaseAncestors(parents, head)
	invalid := referenceInvalidatedBatchIssues(promotions, seen, parents)
	out := map[string][]int64{}
	for _, p := range promotions {
		if !p.referenceBatchContained(seen) {
			continue
		}
		for _, id := range p.IssueIDs {
			// Older records have no commit basis and retain their existing behavior.
			if p.IssueCommits != nil && (len(p.IssueCommits[id]) == 0 || invalid[p.TargetRef][id]) {
				continue
			}
			out[p.ID] = append(out[p.ID], id)
		}
	}
	return out
}

func referenceReleaseAncestors(parents map[issueDeliveryCommit][]issueDeliveryCommit, head issueDeliveryCommit) map[issueDeliveryCommit]bool {
	seen := map[issueDeliveryCommit]bool{}
	pending := []issueDeliveryCommit{head}
	for len(pending) > 0 {
		c := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[c] {
			continue
		}
		seen[c] = true
		pending = append(pending, parents[c]...)
	}
	return seen
}

func (p Promotion) referenceBatchContained(seen map[issueDeliveryCommit]bool) bool {
	return p.Status == PromotionPassed && seen[issueDeliveryCommit{p.Repo, p.ResultSHA}]
}

func referenceInvalidatedBatchIssues(promotions []Promotion, seen map[issueDeliveryCommit]bool, parents map[issueDeliveryCommit][]issueDeliveryCommit) map[string]map[int64]bool {
	out := map[string]map[int64]bool{}
	bases := []Promotion{}
	for _, p := range promotions {
		if p.referenceBatchContained(seen) && len(p.IssueCommits) > 0 {
			bases = append(bases, p)
		}
	}
	for _, later := range promotions {
		if !later.referenceBatchContained(seen) || !later.BatchUncertain && len(later.RevertedCommits) == 0 {
			continue
		}
		referenceInvalidateBatchAncestors(bases, later, parents, out)
	}
	return out
}

func referenceInvalidateBatchAncestors(promotions []Promotion, later Promotion, parents map[issueDeliveryCommit][]issueDeliveryCommit, invalid map[string]map[int64]bool) {
	reverted := map[string]bool{}
	for _, sha := range later.RevertedCommits {
		reverted[sha] = true
	}
	var before map[issueDeliveryCommit]bool
	for _, p := range promotions {
		if p.TargetRef != later.TargetRef || p.ResultSHA == later.ResultSHA {
			continue
		}
		for _, id := range p.IssueIDs {
			if invalid[p.TargetRef][id] || !later.BatchUncertain && !slices.ContainsFunc(p.IssueCommits[id], func(sha string) bool { return reverted[sha] }) {
				continue
			}
			if before == nil {
				before = referenceReleaseAncestors(parents, issueDeliveryCommit{later.Repo, later.ResultSHA})
			}
			if !p.referenceBatchContained(before) {
				continue
			}
			referenceRecordBatchInvalidation(invalid, p.TargetRef, id)
		}
	}
}

func referenceRecordBatchInvalidation(invalid map[string]map[int64]bool, target string, id int64) {
	if invalid[target] == nil {
		invalid[target] = map[int64]bool{}
	}
	invalid[target][id] = true
}

func referenceIssueDeliveryHistory(promotions []Promotion, publications []Publication) map[string]map[string][]IssueActivity {
	passed, _ := promotionHistoryGraph(promotions)
	out := map[string]map[string][]IssueActivity{}
	add := func(repo, ref string, row IssueActivity) {
		if out[repo] == nil {
			out[repo] = map[string][]IssueActivity{}
		}
		rows := append(out[repo][ref], row)
		slices.SortStableFunc(rows, func(a, b IssueActivity) int { return b.Time.Compare(a.Time) })
		out[repo][ref] = rows[:min(50, len(rows))]
	}
	landed := landingHistory(publications, passed, add)
	referenceReleaseHistory(orderedPublications(publications, false), promotions, landed, add)
	return out
}

func referenceReleaseHistory(releases []Publication, promotions []Promotion, landed map[issueDeliveryCommit]map[string]bool, add func(string, string, IssueActivity)) {
	_, parents := promotionHistoryGraph(promotions)
	hasBatch := slices.ContainsFunc(promotions, func(p Promotion) bool { return len(p.IssueIDs) > 0 })
	covered := map[issueDeliveryCommit]int{}
	for _, d := range releases {
		if d.Status != PublicationDelivered || d.Release == nil {
			continue
		}
		var batch map[issueDeliveryCommit]map[string]bool
		if hasBatch {
			batch = referencePromotionReleaseRefs(promotions, referenceReleaseIssues(promotions, parents, issueDeliveryCommit{d.Repo, d.Release.CommitSHA}))
		}
		seen, refs := map[issueDeliveryCommit]bool{}, map[string]bool{}
		pending := []issueDeliveryCommit{{d.Repo, d.Release.CommitSHA}}
		for len(pending) > 0 {
			c := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if seen[c] || covered[c] >= 50 {
				continue
			}
			seen[c] = true
			covered[c]++
			addLandedReleaseRefs(refs, landed[c], batch[c])
			pending = append(pending, parents[c]...)
		}
		at := d.UpdatedAt
		if at.IsZero() {
			at = d.CreatedAt
		}
		for ref := range refs {
			add(d.Repo, ref, IssueActivity{Time: at, Kind: "delivery", Summary: "Published release " + d.Release.Tag, Status: "released", Actor: d.Actor, ReleaseTag: d.Release.Tag})
		}
	}
}

func referencePromotionReleaseRefs(promotions []Promotion, issues map[string][]int64) map[issueDeliveryCommit]map[string]bool {
	out := map[issueDeliveryCommit]map[string]bool{}
	for _, p := range promotions {
		key := issueDeliveryCommit{p.Repo, p.ResultSHA}
		for _, id := range issues[p.ID] {
			if out[key] == nil {
				out[key] = map[string]bool{}
			}
			out[key][IssueDeliveryKey(id)] = true
		}
	}
	return out
}
