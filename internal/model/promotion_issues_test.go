package model

import (
	"strings"
	"testing"
)

func TestPromotionCommitIssues(t *testing.T) {
	fix, revert, restore := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	cases := []struct {
		name           string
		commits        map[string]string
		want, branches bool
	}{
		{"fix", map[string]string{fix: "fix(hold): repair (#42)"}, true, true},
		{"mention", map[string]string{fix: "fix: repair elsewhere; see #42"}, false, true},
		{"foreign qualifier", map[string]string{fix: "fix: repair (other/repo#42)"}, false, true},
		{"body mention", map[string]string{fix: "fix: repair\n\n(#42)"}, false, true},
		{"revert", map[string]string{fix: "fix: repair (#42)", revert: "Revert repair\n\nThis reverts commit " + fix + "."}, false, false},
		{"restore", map[string]string{fix: "fix: repair (#42)", revert: "Revert repair\n\nThis reverts commit " + fix + ".", restore: "Restore repair\n\nThis reverts commit " + revert + "."}, true, false},
		{"cherry picked", map[string]string{restore: "fix: repair (#42)\n\n(cherry picked from commit " + fix + ")"}, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ids, branches := PromotionCommitIssues(tc.commits)
			if ids[42] != tc.want || branches != tc.branches {
				t.Fatal(ids, branches)
			}
		})
	}
}
