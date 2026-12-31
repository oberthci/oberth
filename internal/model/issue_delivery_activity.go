package model

import (
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/workflowpolicy"
)

type issueDeliveryCommit struct{ repo, sha string }

// IssueDeliveryHistory projects the newest 50 delivery events per branch. It
// retains the complete promotion graph while bounding each branch's rows.
// Exact landing receipts and recorded ancestry are required; a pass alone is not landing.
func IssueDeliveryHistory(promotions []Promotion, publications []Publication) map[string]map[string][]IssueActivity {
	passed, parents := promotionHistoryGraph(promotions)
	out := map[string]map[string][]IssueActivity{}
	add := func(repo, ref string, row IssueActivity) {
		if out[repo] == nil {
			out[repo] = map[string][]IssueActivity{}
		}
		rows := append(out[repo][ref], row)
		slices.SortStableFunc(rows, func(a, b IssueActivity) int { return b.Time.Compare(a.Time) })
		out[repo][ref] = rows[:min(50, len(rows))]
	}
	landed := landingHistory(publications, passed, add)
	releaseHistory(orderedPublications(publications, false), promotionHistory{promotions, parents}, landed, add)
	return out
}

func promotionHistoryGraph(promotions []Promotion) (map[string]Promotion, map[issueDeliveryCommit][]issueDeliveryCommit) {
	passed, parents := map[string]Promotion{}, map[issueDeliveryCommit][]issueDeliveryCommit{}
	for _, p := range promotions {
		if p.Status != PromotionPassed {
			continue
		}
		passed[p.ID] = p
		for _, sha := range []string{p.BaseSHA, p.SourceSHA} {
			if sha != "" {
				key := issueDeliveryCommit{p.Repo, p.ResultSHA}
				parents[key] = append(parents[key], issueDeliveryCommit{p.Repo, sha})
			}
		}
	}
	return passed, parents
}

func landingHistory(publications []Publication, passed map[string]Promotion, add func(string, string, IssueActivity)) map[issueDeliveryCommit]map[string]bool {
	landed := map[issueDeliveryCommit]map[string]bool{}
	for _, d := range publications {
		p, ok := passed[d.PromotionID]
		if !ok || !PublicationLandsPromotion(p, d) {
			continue
		}
		key := issueDeliveryCommit{p.Repo, p.ResultSHA}
		if landed[key] == nil {
			landed[key] = map[string]bool{}
		}
		refs := PromotionDeliveryRefs(p.SourceRef, p.IssueIDs)
		for _, ref := range refs {
			landed[key][ref] = true
			at := d.UpdatedAt
			if at.IsZero() {
				at = d.CreatedAt
			}
			add(p.Repo, ref, IssueActivity{Time: at, Kind: "delivery", Summary: "Merged to main", Status: "merged", Actor: d.Actor, PromotionID: p.ID})
		}
	}
	return landed
}

func orderedPublications(publications []Publication, oldestFirst bool) []Publication {
	releases := slices.Clone(publications)
	stamp := func(d Publication) time.Time {
		if d.UpdatedAt.IsZero() {
			return d.CreatedAt
		}
		return d.UpdatedAt
	}
	slices.SortStableFunc(releases, func(a, b Publication) int {
		order := stamp(a).Compare(stamp(b))
		if order == 0 {
			order = comparePublicationReleaseTags(a, b)
		}
		if !oldestFirst {
			return -order
		}
		return order
	})
	return releases
}

func comparePublicationReleaseTags(a, b Publication) int {
	tag := func(d Publication) string {
		if d.Release == nil {
			return ""
		}
		return d.Release.Tag
	}
	tagA, tagB := tag(a), tag(b)
	if order := workflowpolicy.CompareReleaseVersions(strings.TrimPrefix(tagA, "refs/tags/"), strings.TrimPrefix(tagB, "refs/tags/")); order != 0 {
		return order
	}
	return strings.Compare(tagA, tagB)
}

type promotionHistory struct {
	promotions []Promotion
	parents    map[issueDeliveryCommit][]issueDeliveryCommit
}

// Keep every graph edge, but visit each commit for at most 50 releases in the
// requested order: newest for activity, oldest for an explicit link's first release.
func releaseHistory(releases []Publication, graph promotionHistory, landed map[issueDeliveryCommit]map[string]bool, add func(string, string, IssueActivity)) {
	promotions, parents := graph.promotions, graph.parents
	releases = slices.DeleteFunc(releases, func(d Publication) bool { return d.Status != PublicationDelivered || d.Release == nil })
	hasBatch := slices.ContainsFunc(promotions, func(p Promotion) bool { return len(p.IssueIDs) > 0 })
	var batch *promotionReleaseIndex
	if hasBatch {
		heads := make([]issueDeliveryCommit, len(releases))
		for i, d := range releases {
			heads[i] = issueDeliveryCommit{d.Repo, d.Release.CommitSHA}
		}
		batch = newPromotionReleaseIndex(promotions, parents, heads)
	}
	covered := map[issueDeliveryCommit]int{}
	for release, d := range releases {
		seen, refs := map[issueDeliveryCommit]bool{}, map[string]bool{}
		pending := []issueDeliveryCommit{{d.Repo, d.Release.CommitSHA}}
		for len(pending) > 0 {
			c := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if seen[c] || covered[c] >= 50 {
				continue
			}
			seen[c] = true
			covered[c]++
			addLandedReleaseRefs(refs, landed[c], batch.refs(c, release))
			pending = append(pending, parents[c]...)
		}
		at := d.UpdatedAt
		if at.IsZero() {
			at = d.CreatedAt
		}
		for ref := range refs {
			add(d.Repo, ref, IssueActivity{Time: at, Kind: "delivery", Summary: "Published release " + d.Release.Tag, Status: "released", Actor: d.Actor, ReleaseTag: d.Release.Tag})
		}
	}
}

// PublicationLandsPromotion requires the delivered tested result at its target ref.
func PublicationLandsPromotion(p Promotion, d Publication) bool {
	return p.Status == PromotionPassed && d.Repo == p.Repo && d.PromotionID == p.ID && d.Status == PublicationDelivered && d.Ref == p.TargetRef && d.ObjectSHA == p.ResultSHA && d.CommitSHA != nil && *d.CommitSHA == p.ResultSHA
}

// FirstIssueRelease finds the first delivered release containing the recorded branch
// head. It shares receipt and ancestry checks with delivery history.
func FirstIssueRelease(promotions []Promotion, publications []Publication, issue Issue, head string) (IssueActivity, bool) {
	if head == "" {
		return IssueActivity{}, false
	}
	landed := map[issueDeliveryCommit]map[string]bool{{issue.Repo, head}: {issue.Branch: true}}
	var first IssueActivity
	found := false
	_, parents := promotionHistoryGraph(promotions)
	releaseHistory(orderedPublications(publications, true), promotionHistory{promotions, parents}, landed, func(_ string, _ string, row IssueActivity) {
		if !found {
			first, found = row, true
		}
	})
	return first, found
}

func (x *promotionReleaseIndex) refs(c issueDeliveryCommit, release int) map[string]bool {
	if x == nil {
		return nil
	}
	var out map[string]bool
	for _, p := range x.at[c] {
		for _, id := range p.IssueIDs {
			if x.includes(p, id, release) {
				if out == nil {
					out = map[string]bool{}
				}
				out[IssueDeliveryKey(id)] = true
			}
		}
	}
	return out
}

func addLandedReleaseRefs(refs, landed, batch map[string]bool) {
	for ref := range landed {
		if !strings.HasPrefix(ref, "issue:") || batch[ref] {
			refs[ref] = true
		}
	}
}
