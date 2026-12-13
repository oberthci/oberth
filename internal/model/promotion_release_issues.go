package model

import "slices"

// PromotionReleaseIssues is batch-only evidence for this exact release head.
// Directly linked issues continue to use the existing ancestry rule.
func PromotionReleaseIssues(promotions []Promotion, repo, commit string) map[string][]int64 {
	_, parents := promotionHistoryGraph(promotions)
	return promotionReleaseIssues(promotions, parents, issueDeliveryCommit{repo, commit})
}

func promotionReleaseIssues(promotions []Promotion, parents map[issueDeliveryCommit][]issueDeliveryCommit, head issueDeliveryCommit) map[string][]int64 {
	seen := promotionReleaseAncestors(parents, head)
	invalid := invalidatedBatchIssues(promotions, seen, parents)
	out := map[string][]int64{}
	for _, p := range promotions {
		if !p.batchContained(seen) {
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

func promotionReleaseAncestors(parents map[issueDeliveryCommit][]issueDeliveryCommit, head issueDeliveryCommit) map[issueDeliveryCommit]bool {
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

func (p Promotion) batchContained(seen map[issueDeliveryCommit]bool) bool {
	return p.Status == PromotionPassed && seen[issueDeliveryCommit{p.Repo, p.ResultSHA}]
}

func invalidatedBatchIssues(promotions []Promotion, seen map[issueDeliveryCommit]bool, parents map[issueDeliveryCommit][]issueDeliveryCommit) map[string]map[int64]bool {
	out := map[string]map[int64]bool{}
	bases := []Promotion{}
	for _, p := range promotions {
		if p.batchContained(seen) && len(p.IssueCommits) > 0 {
			bases = append(bases, p)
		}
	}
	for _, later := range promotions {
		if !later.batchContained(seen) || !later.BatchUncertain && len(later.RevertedCommits) == 0 {
			continue
		}
		invalidateBatchAncestors(bases, later, parents, out)
	}
	return out
}

func invalidateBatchAncestors(promotions []Promotion, later Promotion, parents map[issueDeliveryCommit][]issueDeliveryCommit, invalid map[string]map[int64]bool) {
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
				before = promotionReleaseAncestors(parents, issueDeliveryCommit{later.Repo, later.ResultSHA})
			}
			if !p.batchContained(before) {
				continue
			}
			recordBatchInvalidation(invalid, p.TargetRef, id)
		}
	}
}

func recordBatchInvalidation(invalid map[string]map[int64]bool, target string, id int64) {
	if invalid[target] == nil {
		invalid[target] = map[int64]bool{}
	}
	invalid[target][id] = true
}
