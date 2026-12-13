package model

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var fixingSubject = regexp.MustCompile(`^fix(?:\([^()\r\n]+\))?!?: .+ \(#([1-9][0-9]*)\)$`)
var revertedCommit = regexp.MustCompile(`(?m)^This reverts commit ([0-9a-f]{40,64})\.$`)

// PromotionCommitIssues recognizes explicit fixing subjects in a new commit
// range. Canonical reverts cancel their target; reverting a revert restores it.
// A range with reverts cannot prove an entire claimed head remains effective.
func PromotionCommitIssues(commits map[string]string) (map[int64]bool, bool) {
	// Reverse revert edges once; memoization keeps the bounded commit range linear.
	reverts := map[string][]string{}
	anyRevert := false
	for sha, message := range commits {
		m := revertedCommit.FindStringSubmatch(message)
		if len(m) > 0 {
			anyRevert = true
			reverts[m[1]] = append(reverts[m[1]], sha)
		}
	}
	state := map[string]int{}
	var active func(string) bool
	active = func(sha string) bool {
		switch state[sha] {
		case 1, 3:
			return false
		case 2:
			return true
		}
		state[sha] = 1
		for _, other := range reverts[sha] {
			if active(other) {
				state[sha] = 3
				return false
			}
		}
		state[sha] = 2
		return true
	}
	ids := map[int64]bool{}
	for sha, message := range commits {
		if !active(sha) {
			continue
		}
		subject, _, _ := strings.Cut(message, "\n")
		m := fixingSubject.FindStringSubmatch(subject)
		if len(m) == 0 {
			continue
		}
		id, err := strconv.ParseInt(m[1], 10, 64)
		if err == nil {
			ids[id] = true
		}
	}
	return ids, !anyRevert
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
