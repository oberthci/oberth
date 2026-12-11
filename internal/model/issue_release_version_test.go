package model

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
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

func TestIssueReleaseTagStartsAtLinkedCommit(t *testing.T) {
	const repo = "origin/team/app"
	for _, ref := range []string{"refs/heads/main", "refs/heads/equivalent"} {
		t.Run(ref, func(t *testing.T) {
			issue := Issue{Repo: repo, Branch: ref}
			release := Publication{Repo: repo, Status: PublicationDelivered, Release: &ReleaseReceipt{Tag: "refs/tags/v1", CommitSHA: "released"}}
			tag, ok := IssueReleaseTag(nil, []Publication{release}, issue, "released")
			if !ok || tag != release.Release.Tag {
				t.Fatal("exact delivered commit ignored", tag, ok)
			}
		})
	}
}

func TestIssueReleaseTagNamesFirstContainingRelease(t *testing.T) {
	const repo = "origin/team/app"
	p := Promotion{Repo: repo, SourceSHA: "branch", ResultSHA: "released", Status: PromotionPassed}
	for _, count := range []int{2, 70} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var publications []Publication
			for i := count; i > 0; i-- {
				publications = append(publications, Publication{Repo: repo, Status: PublicationDelivered, CreatedAt: time.Unix(int64(i), 0), Release: &ReleaseReceipt{Tag: fmt.Sprint("v", i), CommitSHA: p.ResultSHA}})
			}
			// An older receipt updated later is a later delivery.
			publications[0].CreatedAt = time.Unix(0, 0)
			publications[0].UpdatedAt = time.Unix(int64(count), 0)
			tag, ok := IssueReleaseTag([]Promotion{p}, publications, Issue{Repo: repo, Branch: "refs/heads/topic"}, p.SourceSHA)
			if !ok || tag != "v1" {
				t.Fatalf("first containing release = %q, %v; want v1, true", tag, ok)
			}
		})
	}
}

func TestIssueReleaseTagRequiresDeliveredContainment(t *testing.T) {
	const repo = "origin/team/app"
	for _, tc := range []struct {
		name, head, repo string
		status           PublicationStatus
		promotion        *Promotion
		want             bool
	}{
		{name: "exact", head: "released", repo: repo, status: PublicationDelivered, want: true},
		{name: "empty", repo: repo, status: PublicationDelivered},
		{name: "unrecorded ancestry", head: "source", repo: repo, status: PublicationDelivered},
		{name: "other repo", head: "released", repo: "private/team/app", status: PublicationDelivered},
		{name: "pending", head: "released", repo: repo, status: PublicationPending},
		{name: "failed", head: "released", repo: repo, status: PublicationFailed},
		{name: "abandoned", head: "released", repo: repo, status: PublicationAbandoned},
		{name: "recorded ancestor", head: "source", repo: repo, status: PublicationDelivered, promotion: &Promotion{Repo: repo, SourceRef: "refs/heads/another", SourceSHA: "source", ResultSHA: "released", Status: PromotionPassed}, want: true},
		{name: "unpassed ancestor", head: "source", repo: repo, status: PublicationDelivered, promotion: &Promotion{Repo: repo, SourceSHA: "source", ResultSHA: "released", Status: PromotionFailed}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var promotions []Promotion
			if tc.promotion != nil {
				promotions = append(promotions, *tc.promotion)
			}
			release := Publication{Repo: tc.repo, Status: tc.status, Release: &ReleaseReceipt{Tag: "refs/tags/v1", CommitSHA: "released"}}
			tag, ok := IssueReleaseTag(promotions, []Publication{release}, Issue{Repo: repo, Branch: "refs/heads/main"}, tc.head)
			if ok != tc.want || ok && tag != release.Release.Tag {
				t.Fatal("wrong containment", tag, ok)
			}
		})
	}
}
