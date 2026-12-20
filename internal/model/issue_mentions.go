package model

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// MaxCommitIssues bounds the issue associations stored for a single range.
const MaxCommitIssues = 256

var issueMention = regexp.MustCompile(`\(#([1-9][0-9]*)\)`)

// CommitIssueMentions uses non-merge messages and all explicit revert
// markers in the range. If a change for an issue was reverted, a second
// mention in the same range does not restore its attribution.
func CommitIssueMentions(commits map[string]string, reverts []string) []int64 {
	reverted := make(map[string]bool, len(reverts))
	for _, sha := range reverts {
		reverted[sha] = true
	}
	issues := map[int64]bool{}
	for sha, message := range commits {
		if revertedCommit.MatchString(message) {
			continue
		}
		subject, _, _ := strings.Cut(message, "\n")
		for _, match := range issueMention.FindAllStringSubmatch(subject, -1) {
			if id, err := strconv.ParseInt(match[1], 10, 64); err == nil {
				issues[id] = issues[id] || reverted[sha]
			}
		}
	}
	var ids []int64
	for id, wasReverted := range issues {
		if !wasReverted {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}
