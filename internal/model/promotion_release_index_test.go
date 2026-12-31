package model

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestBatchReleaseIndexMatchesReference(t *testing.T) {
	for seed := range int64(600) {
		p, pubs := randomBatchHistory(seed)
		checkBatchHistoryReference(t, seed, p, pubs)
	}
}

func randomBatchHistory(seed int64) ([]Promotion, []Publication) {
	r := rand.New(rand.NewSource(seed))
	p := make([]Promotion, 20+r.Intn(60))
	pubs := []Publication{}
	for i := range p {
		v := Promotion{ID: fmt.Sprint("p", i), Repo: fmt.Sprint("origin/team/app", r.Intn(2)), SourceRef: fmt.Sprint("topic", r.Intn(5)), TargetRef: fmt.Sprint("target", r.Intn(2)), ResultSHA: fmt.Sprint("sha", i), Status: PromotionPassed}
		if r.Intn(6) == 0 {
			v.Status = PromotionFailed
		}
		if i > 0 {
			v.BaseSHA = p[r.Intn(i)].ResultSHA
			v.SourceSHA = p[r.Intn(i)].ResultSHA
		}
		setRandomBatchIssues(r, &v)
		v.BatchUncertain = r.Intn(5) == 0
		if r.Intn(3) == 0 {
			v.RevertedCommits = []string{fmt.Sprint("fix", r.Intn(12))}
		}
		p[i] = v
		if r.Intn(4) != 0 {
			pubs = append(pubs, Publication{ID: fmt.Sprint("land", i), Repo: v.Repo, PromotionID: v.ID, Ref: v.TargetRef, ObjectSHA: v.ResultSHA, CommitSHA: new(v.ResultSHA), Status: PublicationDelivered, UpdatedAt: time.Unix(int64(r.Intn(30)), 0)})
		}
	}
	if seed%10 == 0 {
		for i := range p {
			p[i].BaseSHA = p[r.Intn(len(p))].ResultSHA
		}
	}
	releases := 12
	if seed%20 == 0 {
		releases = 140
	}
	for i := range releases {
		v := p[r.Intn(len(p))]
		d := Publication{ID: fmt.Sprint("release", i), Repo: v.Repo, Release: &ReleaseReceipt{Tag: fmt.Sprintf("v1.0.%d", i), CommitSHA: v.ResultSHA}, Status: PublicationDelivered, CreatedAt: time.Unix(int64(r.Intn(30)), 0)}
		if r.Intn(5) == 0 {
			d.Status = PublicationFailed
		}
		pubs = append(pubs, d)
	}
	r.Shuffle(len(p), func(i, j int) { p[i], p[j] = p[j], p[i] })
	return p, pubs
}

func setRandomBatchIssues(r *rand.Rand, v *Promotion) {
	if r.Intn(3) != 0 {
		v.IssueIDs = []int64{int64(1 + r.Intn(12)), int64(1 + r.Intn(12))}
		if r.Intn(4) != 0 {
			v.IssueCommits = map[int64][]string{}
			for _, id := range v.IssueIDs {
				if r.Intn(5) != 0 {
					v.IssueCommits[id] = []string{fmt.Sprint("fix", r.Intn(12)), fmt.Sprint("fix", r.Intn(12))}
				}
			}
		}
	}
}

func checkBatchHistoryReference(t *testing.T, seed int64, p []Promotion, pubs []Publication) {
	t.Helper()
	_, parents := promotionHistoryGraph(p)
	headMap := map[string][]string{}
	heads := []issueDeliveryCommit{}
	wantUnion := map[string][]int64{}
	for _, d := range pubs {
		if d.Status != PublicationDelivered || d.Release == nil {
			continue
		}
		head := issueDeliveryCommit{d.Repo, d.Release.CommitSHA}
		heads = append(heads, head)
		headMap[d.Repo] = append(headMap[d.Repo], head.sha)
		want := referenceReleaseIssues(p, parents, head)
		if got := PromotionReleaseIssues(p, head.repo, head.sha); !reflect.DeepEqual(got, want) {
			t.Fatalf("seed %d head %v: got %v want %v", seed, head, got, want)
		}
		for id, issues := range want {
			wantUnion[id] = append(wantUnion[id], issues...)
		}
	}
	checkSharedReleaseHeads(t, p, heads)
	checkReleaseUnion(t, p, headMap, wantUnion)
	if got, want := IssueDeliveryHistory(p, pubs), referenceIssueDeliveryHistory(p, pubs); !reflect.DeepEqual(got, want) {
		t.Fatalf("seed %d: activity differs\ngot %v\nwant %v", seed, got, want)
	}
	checkFirstBatchRelease(t, p, pubs)
}

func checkSharedReleaseHeads(t *testing.T, p []Promotion, heads []issueDeliveryCommit) {
	t.Helper()
	_, parents := promotionHistoryGraph(p)
	index := newPromotionReleaseIndex(p, parents, heads)
	for release, head := range heads {
		if got, want := index.issues(release), referenceReleaseIssues(p, parents, head); !reflect.DeepEqual(got, want) {
			t.Fatalf("shared head %v: got %v want %v", head, got, want)
		}
	}
}

func checkReleaseUnion(t *testing.T, p []Promotion, headMap map[string][]string, wantUnion map[string][]int64) {
	t.Helper()
	gotUnion := ReleasedPromotionIssues(p, headMap)
	for _, union := range []map[string][]int64{wantUnion, gotUnion} {
		for id, issues := range union {
			slices.Sort(issues)
			union[id] = slices.Compact(issues)
		}
	}
	if !reflect.DeepEqual(gotUnion, wantUnion) {
		t.Fatalf("union: got %v want %v", gotUnion, wantUnion)
	}
}

func checkFirstBatchRelease(t *testing.T, p []Promotion, pubs []Publication) {
	t.Helper()
	for _, v := range p[:min(3, len(p))] {
		want, found := "", false
		landed := map[issueDeliveryCommit]map[string]bool{{v.Repo, v.ResultSHA}: {v.SourceRef: true}}
		referenceReleaseHistory(orderedPublications(pubs, true), p, landed, func(_, _ string, row IssueActivity) {
			if !found {
				want, found = row.ReleaseTag, true
			}
		})
		first, ok := FirstIssueRelease(p, pubs, Issue{Repo: v.Repo, Branch: v.SourceRef}, v.ResultSHA)
		got := first.ReleaseTag
		if got != want || ok != found {
			t.Fatalf("first release: got %s/%t want %s/%t", got, ok, want, found)
		}
	}
}

func TestBatchReleaseIndexCyclesAndDuplicateResults(t *testing.T) {
	p := []Promotion{
		{ID: "a", Repo: "repo", TargetRef: "main", ResultSHA: "a", BaseSHA: "b", SourceSHA: "a", Status: PromotionPassed, IssueIDs: []int64{1}, IssueCommits: map[int64][]string{1: {"fix"}}},
		{ID: "b", Repo: "repo", TargetRef: "main", ResultSHA: "b", BaseSHA: "a", Status: PromotionPassed, BatchUncertain: true},
		{ID: "c", Repo: "repo", TargetRef: "main", ResultSHA: "b", BaseSHA: "isolated", Status: PromotionPassed, IssueIDs: []int64{2}},
		{ID: "isolated", Repo: "repo", ResultSHA: "isolated", Status: PromotionPassed, IssueIDs: []int64{3}},
	}
	pubs := []Publication{{Repo: "repo", Status: PublicationDelivered, Release: &ReleaseReceipt{CommitSHA: "b"}}}
	checkBatchHistoryReference(t, -1, p, pubs)
}

func TestBatchReleaseIndexVisitsGraphOnce(t *testing.T) {
	for _, n := range []int{1000, 2000, 5000} {
		for _, mode := range []string{"issues", "uncertain", "one issue", "one issue uncertain"} {
			t.Run(fmt.Sprintf("%s/%d", mode, n), func(t *testing.T) {
				p, heads := batchReleaseWorkFixture(n, mode)
				_, parents := promotionHistoryGraph(p)
				x := newPromotionReleaseIndex(p, parents, heads)
				assertBatchReleaseWork(t, x, n, mode)
			})
		}
	}
}

func batchReleaseWorkFixture(n int, mode string) ([]Promotion, []issueDeliveryCommit) {
	p := make([]Promotion, n)
	heads := []issueDeliveryCommit{}
	for i := range p {
		p[i] = Promotion{ID: fmt.Sprint(i), Repo: "repo", TargetRef: "main", BaseSHA: fmt.Sprint(i - 1), SourceSHA: fmt.Sprint(i), ResultSHA: fmt.Sprint(i), Status: PromotionPassed}
		if mode == "issues" || mode == "uncertain" || i == 0 {
			p[i].IssueIDs = []int64{int64(i + 1)}
			p[i].IssueCommits = map[int64][]string{int64(i + 1): {fmt.Sprint(i)}}
		}
		if (mode == "uncertain" || mode == "one issue uncertain") && i%5 == 4 {
			p[i].BatchUncertain = true
		}
		if i%10 == 9 {
			heads = append(heads, issueDeliveryCommit{"repo", p[i].ResultSHA})
		}
	}
	return p, heads
}

func assertBatchReleaseWork(t *testing.T, x *promotionReleaseIndex, n int, mode string) {
	t.Helper()
	if x.work.graphBuilds != 1 || x.work.visitedNodes != n+1 || x.work.visitedEdges != 2*n {
		t.Fatalf("repeated graph work for %d releases: %+v", x.releases, x.work)
	}
	passes := 1
	if mode == "uncertain" || mode == "one issue uncertain" {
		passes = 2
	}
	if x.work.membershipPasses != passes || x.work.projectedNodes != passes*(n+1) {
		t.Fatalf("repeated release projection: %+v", x.work)
	}
	if mode == "issues" && len(x.issues(-1)) != n {
		t.Fatal("missing released issues")
	}
	t.Logf("%d releases: %+v", x.releases, x.work)
}
