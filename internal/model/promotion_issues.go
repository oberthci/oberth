package model

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var fixingSubject = regexp.MustCompile(`^fix(?:\([^()\r\n]+\))?!?: .+ \(#([1-9][0-9]*)\)$`)
var revertedCommit = regexp.MustCompile(`(?m)^This reverts commit ([0-9a-f]{40}|[0-9a-f]{64})\.$`)

// PromotionCommitIssues recognizes only surviving explicit fixing subjects.
// A revert of a revert is uncertain and never restores batch attribution.
func PromotionCommitIssues(commits map[string]string) (map[int64]bool, bool) {
	evidence, branches := promotionIssueCommits(commits)
	ids := map[int64]bool{}
	for id := range evidence {
		ids[id] = true
	}
	return ids, branches
}

func PromotionRevertedCommits(commits map[string]string) []string {
	var out []string
	for _, message := range commits {
		out = append(out, PromotionMessageReverts(message)...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func PromotionMessageReverts(message string) []string {
	var reverts []string
	for _, match := range revertedCommit.FindAllStringSubmatch(message, -1) {
		reverts = append(reverts, match[1])
	}
	return reverts
}

func promotionIssueCommits(commits map[string]string) (map[int64][]string, bool) {
	reverted := PromotionRevertedCommits(commits)
	ids := map[int64][]string{}
	for sha, message := range commits {
		if revertedCommit.MatchString(message) {
			continue
		}
		subject, _, _ := strings.Cut(message, "\n")
		match := fixingSubject.FindStringSubmatch(subject)
		if len(match) == 0 {
			continue
		}
		id, err := strconv.ParseInt(match[1], 10, 64)
		if err == nil {
			ids[id] = append(ids[id], sha)
		}
	}
	for id, commits := range ids {
		if slices.ContainsFunc(commits, func(sha string) bool { return slices.Contains(reverted, sha) }) {
			delete(ids, id)
		}
	}
	return ids, len(reverted) == 0
}

// RecordIssueCommits seals the selected issues' basis without retaining messages.
func (p *Promotion) RecordIssueCommits() {
	p.BatchUncertain = p.Commits == nil
	subjects, _ := promotionIssueCommits(p.Commits)
	p.IssueCommits = nil
	for _, id := range p.IssueIDs {
		if p.IssueCommits == nil {
			p.IssueCommits = map[int64][]string{}
		}
		basis := slices.Clone(subjects[id])
		if len(basis) == 0 {
			// A contained claimed head relies on the range, not on a fixing subject.
			for sha := range p.Commits {
				basis = append(basis, sha)
			}
		}
		slices.Sort(basis)
		p.IssueCommits[id] = basis
	}
	p.RevertedCommits = append(slices.Clone(p.RevertedCommits), PromotionRevertedCommits(p.Commits)...)
	slices.Sort(p.RevertedCommits)
	p.RevertedCommits = slices.Compact(p.RevertedCommits)
}

// IssueDeliveryKey shares the repository evidence index with branch refs.
// A decimal issue key cannot collide with a qualified Git ref.
func IssueDeliveryKey(id int64) string { return "issue:" + strconv.FormatInt(id, 10) }

func PromotionDeliveryRefs(ref string, ids []int64) []string {
	refs := []string{ref}
	for _, id := range ids {
		refs = append(refs, IssueDeliveryKey(id))
	}
	return refs
}

func (p Promotion) DeliversIssue(ref string, id int64) bool {
	return ref != "" && p.SourceRef == ref || slices.Contains(p.IssueIDs, id)
}
