package model

import (
	"slices"
	"time"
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
	releaseHistory(publications, parents, landed, add)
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
		landed[key][p.SourceRef] = true
		at := d.UpdatedAt
		if at.IsZero() {
			at = d.CreatedAt
		}
		add(p.Repo, p.SourceRef, IssueActivity{Time: at, Kind: "delivery", Summary: "Merged to main", Status: "landed", Actor: d.Actor, PromotionID: p.ID})
	}
	return landed
}

// Stop at a commit after 50 newer releases cover it; older receipts cannot
// enter a branch's bounded history through that commit. Keep every graph edge.
func releaseHistory(publications []Publication, parents map[issueDeliveryCommit][]issueDeliveryCommit, landed map[issueDeliveryCommit]map[string]bool, add func(string, string, IssueActivity)) {
	releases := slices.Clone(publications)
	stamp := func(d Publication) time.Time {
		if d.UpdatedAt.IsZero() {
			return d.CreatedAt
		}
		return d.UpdatedAt
	}
	slices.SortStableFunc(releases, func(a, b Publication) int { return stamp(b).Compare(stamp(a)) })
	covered := map[issueDeliveryCommit]int{}
	for _, d := range releases {
		if d.Status != PublicationDelivered || d.Release == nil {
			continue
		}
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
			for ref := range landed[c] {
				refs[ref] = true
			}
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

// IssueReleaseTag names a delivered release containing the recorded branch
// head. It shares receipt and ancestry checks with delivery history.
func IssueReleaseTag(promotions []Promotion, publications []Publication, issue Issue, head string) (string, bool) {
	passed, parents := promotionHistoryGraph(promotions)
	landings := []Publication{}
	for _, d := range publications {
		p := passed[d.PromotionID]
		if p.Repo == issue.Repo && p.SourceRef == issue.Branch && p.SourceSHA == head && head != "" {
			landings = append(landings, d)
		}
	}
	landed := landingHistory(landings, passed, func(string, string, IssueActivity) {})
	tag, found := "", false
	releaseHistory(publications, parents, landed, func(_ string, _ string, row IssueActivity) {
		if !found {
			tag, found = row.ReleaseTag, true
		}
	})
	return tag, found
}
