package model

import (
	"slices"
	"strings"
	"testing"
)

func TestCommitIssueMentionsDeduplicateSubjectsAndExcludeReverts(t *testing.T) {
	sha := strings.Repeat("a", 40)
	got := CommitIssueMentions(map[string]string{
		sha: "refactor (#5) interrupted work",
		"b": "perf: another part (#5) and (#8) with text (#11)\n\nbody (#12)",
		"c": "Revert (#15)\n\nThis reverts commit " + sha + ".",
		"d": "docs: explanation (#8) (#0) (#90000000000000000000)",
		"e": "Join the parts (#21, #22) and (#23 #24) and (#25 and #26)",
		"f": "Leave out (#31, later) and (see #32)",
	}, []string{sha})
	if !slices.Equal(got, []int64{8, 11, 21, 22, 23, 24, 25, 26}) {
		t.Fatalf("issue mentions = %v", got)
	}
}
