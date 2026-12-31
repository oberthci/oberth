package model

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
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
			first, ok := FirstIssueRelease(nil, []Publication{release}, issue, "released")
			tag := first.ReleaseTag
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
			first, ok := FirstIssueRelease([]Promotion{p}, publications, Issue{Repo: repo, Branch: "refs/heads/topic"}, p.SourceSHA)
			tag := first.ReleaseTag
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
			first, ok := FirstIssueRelease(promotions, []Publication{release}, Issue{Repo: repo, Branch: "refs/heads/main"}, tc.head)
			tag := first.ReleaseTag
			if ok != tc.want || ok && tag != release.Release.Tag {
				t.Fatal("wrong containment", tag, ok)
			}
		})
	}
}

func TestIssueReleaseTagTimestampTiesIgnoreInputOrder(t *testing.T) {
	for _, stamps := range []string{"updated", "created", "missing"} {
		for _, tags := range [][]string{
			{"refs/tags/v1.9.0", "refs/tags/v1.10.0", "refs/tags/v2.0.0"},
			{"refs/tags/v1.10.0-rc.2", "refs/tags/v1.10.0-rc.10", "refs/tags/v1.10.0"},
			{"refs/tags/v1.10.0", "refs/tags/v1.10.0-r2", "refs/tags/v1.10.0-r10"},
			{"refs/tags/v1.10.0-r2", "refs/tags/v1.10.0-r10"},
			{"refs/tags/v1.9.0", "v1.9.0"},
			{"release-a", "release-b"},
		} {
			t.Run(stamps+"/"+tags[0], func(t *testing.T) {
				checkIssueReleaseTagPermutations(t, stamps, tags)
			})
		}
	}
}

func checkIssueReleaseTagPermutations(t *testing.T, stamps string, tags []string) {
	t.Helper()
	const repo = "origin/team/app"
	p := Promotion{Repo: repo, SourceSHA: "branch", ResultSHA: "released", Status: PromotionPassed}
	publications := make([]Publication, len(tags))
	for i, tag := range tags {
		d := Publication{Repo: repo, Status: PublicationDelivered, Release: &ReleaseReceipt{Tag: tag, CommitSHA: p.ResultSHA}}
		switch stamps {
		case "updated":
			d.CreatedAt, d.UpdatedAt = time.Unix(int64(i), 0), time.Unix(100, 0)
		case "created":
			d.CreatedAt = time.Unix(100, 0)
		}
		publications[i] = d
	}
	random := rand.New(rand.NewPCG(2319, 2))
	for permutation := range 128 {
		random.Shuffle(len(publications), func(i, j int) { publications[i], publications[j] = publications[j], publications[i] })
		first, ok := FirstIssueRelease([]Promotion{p}, publications, Issue{Repo: repo, Branch: "refs/heads/topic"}, p.SourceSHA)
		tag := first.ReleaseTag
		if !ok || tag != tags[0] {
			t.Fatalf("shuffle %d: first release = %q, %v; want %q, true", permutation, tag, ok, tags[0])
		}
	}
}

func TestIssueDeliveryActivityTimestampTiesUseNewestVersions(t *testing.T) {
	const repo = "origin/team/app"
	p := Promotion{ID: "p", Repo: repo, SourceRef: "topic", TargetRef: "main", ResultSHA: "released", Status: PromotionPassed}
	publications := []Publication{{Repo: repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: PublicationDelivered}}
	for i := range 70 {
		publications = append(publications, Publication{Repo: repo, Status: PublicationDelivered, UpdatedAt: time.Unix(100, 0), Release: &ReleaseReceipt{Tag: fmt.Sprintf("refs/tags/v1.%d.0", i), CommitSHA: p.ResultSHA}})
	}
	random := rand.New(rand.NewPCG(2319, 2))
	for permutation := range 128 {
		random.Shuffle(len(publications), func(i, j int) { publications[i], publications[j] = publications[j], publications[i] })
		rows := IssueDeliveryHistory([]Promotion{p}, publications)[repo][p.SourceRef]
		if len(rows) != 50 {
			t.Fatalf("shuffle %d: rows = %d; want 50", permutation, len(rows))
		}
		for i, row := range rows {
			if want := fmt.Sprintf("refs/tags/v1.%d.0", 69-i); row.ReleaseTag != want {
				t.Fatalf("shuffle %d: row %d release = %q; want %q", permutation, i, row.ReleaseTag, want)
			}
		}
	}
}
