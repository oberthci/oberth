package model

import (
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestIssueWorkspaceValidation(t *testing.T) {
	for _, test := range []struct {
		name  string
		issue Issue
		patch IssuePatch
		want  string
	}{
		{"labels", Issue{}, IssuePatch{Labels: []string{" Verified  in Walk ", "verified in walk", "v1.2:ok-test"}}, ""},
		{"empty", Issue{}, IssuePatch{Labels: []string{"  "}}, "invalid label length"},
		{"long", Issue{}, IssuePatch{Labels: []string{strings.Repeat("a", 21)}}, "invalid label length"},
		{"many", Issue{}, IssuePatch{Labels: []string{"a", "b", "c", "d", "e", "f", "g"}}, "too many labels"},
		{"unsafe", Issue{}, IssuePatch{Labels: []string{"<script>"}}, "invalid label"},
		{"newline", Issue{}, IssuePatch{Labels: []string{"a\nb"}}, "invalid label"},
		{"unicode", Issue{}, IssuePatch{Labels: []string{"é"}}, "invalid label"},
		{"negative", Issue{}, IssuePatch{Milestone: new(int64(-1))}, "invalid milestone ID"},
		{"manual due", Issue{Kind: IssueManual}, IssuePatch{Due: new("2026-12-31")}, "due requires a milestone"},
		{"manual clear due", Issue{Kind: IssueManual}, IssuePatch{Due: new("")}, "due requires a milestone"},
		{"bad date", Issue{Kind: IssueMilestone}, IssuePatch{Due: new("2026-02-29")}, "invalid due date"},
		{"timestamp", Issue{Kind: IssueMilestone}, IssuePatch{Due: new("2026-12-31T00:00:00Z")}, "invalid due date"},
		{"leap date", Issue{Kind: IssueMilestone}, IssuePatch{Due: new("2028-02-29")}, ""},
		{"CI branch", Issue{Kind: IssueCI}, IssuePatch{Branch: new("other")}, "code requires a manual issue"},
		{"CI clear repo", Issue{Kind: IssueCI}, IssuePatch{Repo: new("")}, "code requires a manual issue"},
		{"milestone branch", Issue{Kind: IssueMilestone}, IssuePatch{Branch: new("other")}, "code requires a manual issue"},
		{"milestone clear branch", Issue{Kind: IssueMilestone}, IssuePatch{Branch: new("")}, "code requires a manual issue"},
		{"repo milestone", Issue{Kind: IssueMilestone, Repo: "origin/team/repo"}, IssuePatch{}, "milestones belong to an upstream"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := test.patch.ApplyWorkspace(test.issue)
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || publicerr.Classify(err).Reason() != test.want || len(test.want) > 40 {
				t.Fatal("validation", err, test.want)
			}
		})
	}
}

func TestIssueWorkspacePatchAndClone(t *testing.T) {
	original := Issue{Priority: IssueMedium, Kind: IssueMilestone, Milestone: new(int64(9)), Due: "2026-12-31", Labels: []string{"old"}}
	patch := IssuePatch{Labels: []string{"B", "a", "a"}, Milestone: new(int64(0)), Due: new("")}
	got, err := patch.ApplyWorkspace(original.Clone())
	if err != nil || !reflect.DeepEqual(got.Labels, []string{"a", "b"}) || got.Milestone != nil || got.Due != "" {
		t.Fatal(got, err)
	}
	if original.Labels[0] != "old" || *original.Milestone != 9 || patch.Labels[0] != "B" {
		t.Fatal("input alias")
	}
	unchanged, err := (IssuePatch{}).ApplyWorkspace(original)
	if err != nil || !reflect.DeepEqual(original, unchanged) {
		t.Fatal("omission changed issue", unchanged, err)
	}
	cleared, err := (IssuePatch{Labels: []string{}}).ApplyWorkspace(original)
	if err != nil || len(cleared.Labels) != 0 {
		t.Fatal("empty set did not clear", cleared, err)
	}
}

func TestIssueWorkspacePatchClone(t *testing.T) {
	patch := IssuePatch{Labels: []string{"B"}, Milestone: new(int64(0)), Due: new("")}
	cloned := patch.Clone()
	cloned.Labels[0], *cloned.Milestone, *cloned.Due = "x", 10, "x"
	if patch.Labels[0] != "B" || *patch.Milestone != 0 || *patch.Due != "" {
		t.Fatal("patch clone aliases")
	}
}

func TestMilestoneLinkValidation(t *testing.T) {
	root := Issue{ID: 1, Kind: IssueMilestone, Upstream: "origin"}
	for _, test := range []struct {
		name          string
		child, parent Issue
		children      bool
		want          string
	}{
		{"closed parent", Issue{ID: 2, Kind: IssueManual, State: IssueOpen}, Issue{ID: 1, Kind: IssueMilestone, State: IssueClosed}, false, ""},
		{"ordinary", Issue{ID: 2, Kind: IssueManual, Upstream: "origin"}, root, false, ""},
		{"child", Issue{ID: 2, Kind: IssueMilestone, Upstream: "origin"}, root, false, ""},
		{"self", root, root, false, "milestone cannot link to itself"},
		{"non milestone", root, Issue{ID: 2, Kind: IssueManual}, false, "target is not a milestone"},
		{"cycle", root, Issue{ID: 2, Kind: IssueMilestone, Milestone: new(int64(1))}, false, "milestone cycle"},
		{"depth", root, Issue{ID: 2, Kind: IssueMilestone, Milestone: new(int64(3))}, false, "milestones nest one level deep"},
		{"parent move", Issue{ID: 2, Kind: IssueMilestone}, root, true, "milestones nest one level deep"},
		{"foreign", Issue{ID: 2, Upstream: "other"}, root, false, "milestone scope mismatch"},
		{"global", Issue{ID: 2, Upstream: "other"}, Issue{ID: 1, Kind: IssueMilestone, Upstream: "global"}, false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := test.child.ValidateMilestoneLink(test.parent, test.children)
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || publicerr.Classify(err).Reason() != test.want || len(test.want) > 40 {
				t.Fatal(err)
			}
		})
	}
}

func TestIssueRepositoryStaysInsideUpstream(t *testing.T) {
	outside := func(err error, next string) bool {
		problem := publicerr.Classify(err)
		return err != nil && problem.Reason() == "repo is outside the issue upstream" && strings.Contains(problem.Detail, next)
	}
	manual := Issue{ID: 3, Revision: 2, Kind: IssueManual, Upstream: "origin", Repo: "other/team/repo"}
	if _, err := manual.NormalizeWorkspace(); !outside(err, `issue_update {"id":3,"expected_revision":2,"repo":"<repository in origin>"`) {
		t.Fatal(err)
	}
	if _, err := (Issue{Kind: IssueManual, Upstream: "origin", Repo: "other/team/repo"}).NormalizeWorkspace(); !outside(err, "issue_create") {
		t.Fatal(err)
	}
	// A CI record's pair follows its run: other edits pass, a move is checked.
	ci := Issue{ID: 4, Kind: IssueCI, Upstream: "moved", Repo: "origin/team/repo"}
	if _, err := (IssuePatch{Labels: []string{"seen"}}).ApplyWorkspace(ci); err != nil {
		t.Fatal(err)
	}
	if _, err := (IssuePatch{Upstream: new("other")}).ApplyWorkspace(ci); !outside(err, `issue_get {"id":4}`) {
		t.Fatal(err)
	}
	if v, err := (IssuePatch{Upstream: new("origin")}).ApplyWorkspace(ci); err != nil || v.Upstream != "origin" {
		t.Fatal(v, err)
	}
}
