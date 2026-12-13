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
		{"restore", map[string]string{fix: "fix: repair (#42)", revert: "Revert repair\n\nThis reverts commit " + fix + ".", restore: "Restore repair\n\nThis reverts commit " + revert + "."}, false, false},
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

func TestPromotionIssueCommitBasisAndClone(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	p := Promotion{IssueIDs: []int64{1, 2}, Commits: map[string]string{a: "fix: repair (#1)", b: "refactor: claimed repair"}}
	p.RecordIssueCommits()
	if len(p.IssueCommits[1]) != 1 || len(p.IssueCommits[2]) != 2 {
		t.Fatal("wrong subject or claimed-range basis", p.IssueCommits)
	}
	clone := p.Clone()
	clone.IssueCommits[1][0] = "changed"
	clone.IssueCommits[2] = nil
	if p.IssueCommits[1][0] != a || len(p.IssueCommits[2]) != 2 {
		t.Fatal("clone mutated sealed evidence", p.IssueCommits)
	}
	p.Commits = map[string]string{b: "Revert repair\n\nThis reverts commit " + a + "."}
	p.RecordIssueCommits()
	clone = p.Clone()
	clone.RevertedCommits[0] = "changed"
	if p.RevertedCommits[0] != a {
		t.Fatal("clone mutated revert evidence")
	}
}

func TestPromotionCanonicalRevertRequiresFullHash(t *testing.T) {
	for _, size := range []int{39, 40, 41, 63, 64, 65} {
		got := PromotionRevertedCommits(map[string]string{"revert": "Revert repair\n\nThis reverts commit " + strings.Repeat("a", size) + "."})
		want := size == 40 || size == 64
		if (len(got) == 1) != want {
			t.Fatal("wrong canonical hash length", size, got)
		}
	}
}
