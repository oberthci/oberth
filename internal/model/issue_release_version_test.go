package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestIssueDeliveryActivityReleaseVersion(t *testing.T) {
	p := Promotion{ID: "p", Repo: "origin/team/app", SourceRef: "topic", TargetRef: "main", ResultSHA: "sha", Status: PromotionPassed}
	d := Publication{Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: PublicationDelivered}
	release := Publication{Repo: p.Repo, Release: &ReleaseReceipt{Tag: "v1", CommitSHA: p.ResultSHA}, Status: PublicationDelivered}
	rows := IssueDeliveryHistory([]Promotion{p}, []Publication{d, release})[p.Repo][p.SourceRef]
	found := false
	for _, row := range rows {
		if row.Status == "released" {
			found = true
			raw, err := json.Marshal(row)
			if err != nil || !strings.Contains(string(raw), `"release_tag":"v1"`) {
				t.Fatal("release version missing", string(raw), err)
			}
		}
	}
	if !found {
		t.Fatal("release row missing")
	}
}

func TestIssueCodePatchReleaseAssociation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		patch IssuePatch
		keep  bool
	}{
		{"omitted", IssuePatch{}, true},
		{"labels", IssuePatch{Labels: []string{"ready"}}, true},
		{"same repo", IssuePatch{Repo: new("origin/team/app")}, true},
		{"same branch", IssuePatch{Branch: new("topic")}, true},
		{"qualified branch", IssuePatch{Branch: new("refs/heads/topic")}, true},
		{"different repo", IssuePatch{Repo: new("origin/team/other")}, false},
		{"different branch", IssuePatch{Branch: new("other")}, false},
		{"clear branch", IssuePatch{Branch: new("")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var issue Issue
			if err := json.Unmarshal([]byte(`{"kind":"manual","upstream":"origin","repo":"origin/team/app","branch":"refs/heads/topic","released_in":"v1"}`), &issue); err != nil {
				t.Fatal(err)
			}
			got, err := tc.patch.ApplyWorkspace(issue)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), `"released_in":"v1"`) != tc.keep {
				t.Fatal("wrong release association", string(raw))
			}
		})
	}
}
