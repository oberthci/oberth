package model

// IssueDeliveryActivity uses exact landing receipts and recorded promotion
// ancestry, just like observed delivery. A passing promotion alone is not landing.
func IssueDeliveryActivity(repo, ref string, promotions []Promotion, publications []Publication) []IssueActivity {
	targets, landed := issueLandingPromotions(repo, ref, promotions, publications)
	parents := map[string][]string{}
	for _, p := range promotions {
		if p.Repo == repo && p.Status == PromotionPassed {
			parents[p.ResultSHA] = append(parents[p.ResultSHA], p.BaseSHA, p.SourceSHA)
		}
	}
	rows := []IssueActivity{}
	for _, d := range publications {
		if d.Repo != repo || d.Status != PublicationDelivered {
			continue
		}
		at := d.UpdatedAt
		if at.IsZero() {
			at = d.CreatedAt
		}
		if p, ok := targets[d.PromotionID]; ok && PublicationLandsPromotion(p, d) {
			rows = append(rows, IssueActivity{Time: at, Kind: "delivery", Summary: "Merged to main", Status: "landed", Actor: d.Actor, PromotionID: p.ID})
		}
		if d.Release != nil && issueReleaseContains(d.Release.CommitSHA, landed, parents) {
			rows = append(rows, IssueActivity{Time: at, Kind: "delivery", Summary: "Published release " + d.Release.Tag, Status: "released", Actor: d.Actor})
		}
	}
	return rows
}

func issueLandingPromotions(repo, ref string, promotions []Promotion, publications []Publication) (map[string]Promotion, map[string]bool) {
	targets := map[string]Promotion{}
	landed := map[string]bool{}
	for _, p := range promotions {
		if p.Repo == repo && p.SourceRef == ref && p.Status == PromotionPassed {
			targets[p.ID] = p
		}
	}
	for _, d := range publications {
		if p, ok := targets[d.PromotionID]; ok && PublicationLandsPromotion(p, d) {
			landed[p.ResultSHA] = true
		}
	}
	return targets, landed
}

func issueReleaseContains(commit string, landed map[string]bool, parents map[string][]string) bool {
	seen := map[string]bool{}
	pending := []string{commit}
	for len(pending) > 0 {
		sha := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[sha] {
			continue
		}
		seen[sha] = true
		if landed[sha] {
			return true
		}
		pending = append(pending, parents[sha]...)
	}
	return false
}

// PublicationLandsPromotion requires the delivered tested result at its target ref.
func PublicationLandsPromotion(p Promotion, d Publication) bool {
	return p.Status == PromotionPassed && d.Repo == p.Repo && d.PromotionID == p.ID && d.Status == PublicationDelivered && d.Ref == p.TargetRef && d.ObjectSHA == p.ResultSHA && d.CommitSHA != nil && *d.CommitSHA == p.ResultSHA
}
