package fake

import (
	"context"
	"encoding/json"

	"maps"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (m *runMemory) issueDelivery(b stateport.IssueBranch) string {
	return m.issueDeliveryFor(b, b.IssueID)
}

// An attribution ID of zero retains branch-only evidence for automatic closure.
func (m *runMemory) issueDeliveryFor(b stateport.IssueBranch, attributionID int64) string {
	contained, direct, candidates := m.issueLandingCandidates(b, attributionID)
	if len(contained) == 0 {
		return "none"
	}
	m.issueContainment(b.Repo, contained)
	m.issueContainment(b.Repo, direct)
	for _, d := range m.publications {
		if d.Repo != b.Repo || d.Status != model.PublicationDelivered || d.Release == nil || !contained[d.Release.CommitSHA] {
			continue
		}
		if direct[d.Release.CommitSHA] {
			return "released"
		}
		for id, issues := range model.PromotionReleaseIssues(slices.Collect(maps.Values(m.promotions)), b.Repo, d.Release.CommitSHA) {
			if candidates[id] && slices.Contains(issues, attributionID) {
				return "released"
			}
		}
	}
	return "merged"
}

func (m *runMemory) issueLandingCandidates(b stateport.IssueBranch, attributionID int64) (map[string]bool, map[string]bool, map[string]bool) {
	contained, direct := map[string]bool{}, map[string]bool{}
	candidates := map[string]bool{}
	for _, p := range m.promotions {
		if _, ok := m.issuePromotionLanding(b, attributionID, p); !ok {
			continue
		}
		contained[p.ResultSHA] = true
		candidates[p.ID] = true
		if b.Ref != "" && p.SourceRef == b.Ref {
			direct[p.ResultSHA] = true
		}
	}
	return contained, direct, candidates
}

func (m *runMemory) issuePromotionLanding(b stateport.IssueBranch, attributionID int64, p model.Promotion) (time.Time, bool) {
	if p.Status != model.PromotionPassed || p.Repo != b.Repo || !p.DeliversIssue(b.Ref, attributionID) || !m.issueAfterFloor(b, p) {
		return time.Time{}, false
	}
	var first time.Time
	found := false
	for _, d := range m.publications {
		if !model.PublicationLandsPromotion(p, d) {
			continue
		}
		found = true
		at := d.UpdatedAt
		if at.IsZero() {
			at = d.CreatedAt
		}
		if first.IsZero() || !at.IsZero() && at.Before(first) {
			first = at
		}
	}
	return first, found
}

func (m *runMemory) issueContainment(repo string, contained map[string]bool) {
	for changed := true; changed; {
		changed = false
		for _, p := range m.promotions {
			if p.Repo == repo && p.Status == model.PromotionPassed && !contained[p.ResultSHA] && (contained[p.BaseSHA] || contained[p.SourceSHA]) {
				contained[p.ResultSHA] = true
				changed = true
			}
		}
	}
}

func (f *Runs) IssueActivity(ctx context.Context, q stateport.IssueActivityQuery) ([]model.IssueActivity, error) {
	if !q.Valid() {
		return nil, runProblem(publicerr.InvalidInput)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "IssueActivity", false); err != nil {
		return nil, err
	}
	if q.All {
		v, ok := f.data.issues[q.IssueID]
		if !ok || !issueInScope(v, q.Scope) {
			return nil, runProblem(publicerr.NotFound)
		}
		q.Repo, q.Ref = v.Repo, v.Branch
	}
	branch := f.data.issueBranchRuns(q.IssueBranch)
	out := f.data.issueRunActivity(branch)
	out = append(out, f.data.issuePublicationActivity(q.IssueBranch, branch)...)
	out = append(out, f.data.issueEventActivity(q.IssueBranch, branch)...)
	out = append(out, f.data.issueAuditActivity(q.IssueBranch, branch)...)
	if q.All {
		out = append(out, f.data.issueHistoryActivity(q)...)
	}

	out = slices.DeleteFunc(out, func(v model.IssueActivity) bool { return !q.All && v.Time.Before(q.Since) || v.Time.After(q.Until) })
	slices.SortFunc(out, issueActivityOrder)
	return out[:min(model.IssueActivityLimit, len(out))], nil
}

func (m *runMemory) issueRunActivity(branch map[string]bool) []model.IssueActivity {
	out := []model.IssueActivity{}
	for id := range branch {
		r := m.runs[id]
		v := model.IssueActivity{Time: r.CreatedAt, Kind: "run", Summary: "Branch run", Status: string(r.Status), Actor: r.Origin.Actor, RunID: r.ID}
		out = append(out, v)
		if r.Origin.ResumedFrom != "" {
			v.Kind, v.Summary = "resume", "Continued on a fixed commit"
			out = append(out, v)
		}
	}
	return out
}

func (m *runMemory) issueAttempt(b stateport.IssueBranch, branch map[string]bool, id string) (model.Promotion, bool) {
	p, ok := m.promotions[id]
	return p, ok && branch[p.SourceRunID] && p.Repo == b.Repo && p.SourceRef == b.Ref
}

func (m *runMemory) issueEventActivity(b stateport.IssueBranch, branch map[string]bool) []model.IssueActivity {
	var out []model.IssueActivity
	for _, e := range m.events {
		if e.Repo != b.Repo {
			continue
		}
		if branch[e.RunID] && e.Kind == string(model.EventRunHeld) {
			out = append(out, model.IssueActivity{Time: e.At, Kind: "hold", Summary: "Waiting for a fix", Status: "held", RunID: e.RunID})
		}

	}
	return out
}

func (m *runMemory) issueAuditActivity(b stateport.IssueBranch, branch map[string]bool) []model.IssueActivity {
	var out []model.IssueActivity
	for _, a := range m.audits {
		if branch[a.ResourceID] && a.Action == "run.assist" && issueResumeAudit(a) {
			out = append(out, model.IssueActivity{Time: a.CreatedAt, Kind: "resume", Summary: "Resume requested", Status: "requested", Actor: a.Actor, RunID: a.ResourceID})
		}

	}
	for _, p := range m.promotions {
		if _, ok := m.issueAttempt(b, branch, p.ID); !ok {
			continue
		}
		if p.RequestedAt != nil {
			out = append(out, model.IssueActivity{Time: *p.RequestedAt, Kind: "promote", Summary: "Promotion requested", Status: "pending", Actor: p.Actor, RunID: p.SourceRunID, PromotionID: p.ID})
		}
		if p.FinishedAt != nil {
			out = append(out, model.IssueActivity{Time: *p.FinishedAt, Kind: "promote", Summary: "Promotion finished", Status: string(p.Status), Actor: p.Actor, RunID: p.SourceRunID, PromotionID: p.ID})
		}
	}

	return out
}

func issueResumeAudit(a model.AuditAction) bool {
	var details stateport.HoldAudit
	return json.Unmarshal([]byte(a.Details), &details) == nil && details.Cycle != nil && details.Cycle.Operation == "resume"
}

func issueActivityOrder(a, b model.IssueActivity) int {
	if c := b.Time.Compare(a.Time); c != 0 {
		return c
	}
	if c := strings.Compare(a.Kind, b.Kind); c != 0 {
		return c
	}
	if c := strings.Compare(a.RunID, b.RunID); c != 0 {
		return c
	}
	return strings.Compare(a.PromotionID, b.PromotionID)
}

func (m *runMemory) issueAfterFloor(b stateport.IssueBranch, p model.Promotion) bool {
	if b.IssueID == 0 {
		return true
	}
	issue, ok := m.issues[b.IssueID]
	source, found := m.runs[p.SourceRunID]
	if !ok || !found || source.Repo != b.Repo {
		return false
	}
	if source.CommitSHA == nil || *source.CommitSHA != p.SourceSHA {
		return false
	}
	source = m.firstIssueSource(source)
	if issue.Kind != model.IssueManual {
		return false
	}
	floor := issue.CreatedAt
	if issue.ReopenedAt != nil && issue.ReopenedAt.After(floor) {
		floor = *issue.ReopenedAt
	}
	return source.CreatedAt.After(floor)
}

func (m *runMemory) firstIssueSource(source stateport.Run) stateport.Run {
	// Retesting a previously observed old commit does not make that code new.
	for _, r := range m.runs {
		if r.Repo == source.Repo && r.CommitSHA != nil && *r.CommitSHA == *source.CommitSHA && r.Sequence < source.Sequence {
			source = r
		}
	}
	return source
}

func (m *runMemory) issueBranchRuns(b stateport.IssueBranch) map[string]bool {
	branch := map[string]bool{}
	for _, r := range m.runs {
		if r.Repo == b.Repo && r.Ref == b.Ref {
			branch[r.ID] = true
		}
	}
	return branch
}
func (m *runMemory) issuePublicationActivity(b stateport.IssueBranch, branch map[string]bool) []model.IssueActivity {
	out := []model.IssueActivity{}
	for _, p := range m.publications {
		if branch[p.RunID] && p.Repo == b.Repo && p.Ref == b.Ref {
			out = append(out, model.IssueActivity{Time: p.CreatedAt, Kind: "push", Summary: "Branch publication", Status: string(p.Status), Actor: p.Actor, RunID: p.RunID})
		}
	}
	return out
}
func (m *runMemory) issueHistoryActivity(q stateport.IssueActivityQuery) []model.IssueActivity {
	out := []model.IssueActivity{}
	v := m.issues[q.IssueID]
	for _, e := range m.events {
		history := e.Kind == string(model.EventIssueUpdated) || e.Kind == string(model.EventIssueLeased) || e.Kind == string(model.EventIssueReleased)
		if history && e.IssueID == q.IssueID && e.Repo == v.Repo && e.Upstream == v.Upstream {
			out = append(out, stateport.IssueEventActivity(e)...)
		}
	}
	return append(out, model.IssueDeliveryHistory(slices.Collect(maps.Values(m.promotions)), slices.Collect(maps.Values(m.publications)))[q.Repo][q.Ref]...)
}

func (m *runMemory) closeReleasedIssues(repo, actor string) error {
	for _, v := range m.issues {
		if v.Repo == repo {
			if err := m.closeLinkedReleasedIssue(v, actor); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *runMemory) closeLinkedReleasedIssue(v model.Issue, actor string) error {
	if v.AwaitingVerification != nil || v.State != model.IssueOpen || v.Kind != model.IssueManual || v.Repo == "" || v.Branch == "" {
		return nil
	}
	if m.issueDeliveryFor(stateport.IssueBranch{IssueID: v.ID, Repo: v.Repo, Ref: v.Branch}, 0) != "released" {
		return nil
	}
	return m.closeReleasedIssue(v, actor, m.releasedIssueSource(v))
}
func (m *runMemory) releasedIssueSource(v model.Issue) string {
	var sha string
	if v.VerifyLive {
		b := stateport.IssueBranch{IssueID: v.ID, Repo: v.Repo, Ref: v.Branch}
		var latest time.Time
		for _, p := range m.promotions {
			if _, ok := m.issuePromotionLanding(b, 0, p); !ok {
				continue
			}
			at := m.firstIssueSource(m.runs[p.SourceRunID]).CreatedAt
			if at.Before(latest) || at.Equal(latest) && p.SourceSHA <= sha {
				continue
			}
			_, found := model.IssueReleaseTag(slices.Collect(maps.Values(m.promotions)), slices.Collect(maps.Values(m.publications)), v, p.ResultSHA)
			if found {
				latest, sha = at, p.SourceSHA
			}
		}
	}
	return sha
}

func (m *runMemory) closeReleasedIssue(v model.Issue, actor, sha string) error {
	fix := model.IssueVerification{SHA: sha}
	if v.VerifyLive {
		var first int64
		for _, r := range m.runs {
			if r.Repo == v.Repo && r.Ref == v.Branch && r.CommitSHA != nil && *r.CommitSHA == sha &&
				r.Origin.Trigger == model.TriggerBranch && r.Origin.RerunOf == "" && (first == 0 || r.Sequence < first) {
				first, fix.Pusher = r.Sequence, r.Origin.Actor
			}
		}
	}
	events := stateport.ReleaseIssue(&v, fix, actor, m.now)
	if err := m.saveIssue(v); err != nil {
		return err
	}
	return m.appendEvents(events)
}

func (m *runMemory) closeExplicitlyLinkedIssue(v model.Issue, action stateport.Action) error {
	if v.AwaitingVerification != nil || v.State != model.IssueOpen || v.Kind != model.IssueManual || v.Repo == "" || v.Branch == "" {
		return nil
	}
	key := v.Repo + "\x00" + v.Branch
	if m.deletedBranches[key] {
		return nil
	}
	head := m.receivedHeads[key].ObjectSHA
	if head == "" || !action.MatchesIssueHead(v, head) {
		return nil
	}
	tag, found := model.IssueReleaseTag(slices.Collect(maps.Values(m.promotions)), slices.Collect(maps.Values(m.publications)), v, head)
	if !found {
		return nil
	}
	v.ReleasedIn = tag
	return m.closeReleasedIssue(v, "system", head)
}

func (m *runMemory) closeUnchangedIssueLink(v model.Issue, p model.IssuePatch, action stateport.Action) (model.Issue, error) {
	if p.Repo != nil || p.Branch != nil {
		if err := m.closeExplicitlyLinkedIssue(v, action); err != nil {
			return v, err
		}
		if closed := m.issues[v.ID]; closed.Revision != v.Revision {
			return closed.Clone(), nil
		}
	}
	return v, noRunChange{}
}
