package fake

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) IssueDeliveries(ctx context.Context, branches []stateport.IssueBranch) (map[stateport.IssueBranch]string, error) {
	if len(branches) > stateport.RunPageLimit {
		return nil, runProblem(publicerr.InvalidInput)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "IssueDeliveries", false); err != nil {
		return nil, err
	}
	out := map[stateport.IssueBranch]string{}
	for _, b := range branches {
		out[b] = f.data.issueDelivery(b)
	}
	return out, nil
}

func (m *runMemory) issueDelivery(b stateport.IssueBranch) string {
	contained := map[string]bool{}
	for _, p := range m.promotions {
		if p.Repo == b.Repo && p.SourceRef == b.Ref && m.issueAfterFloor(b, p) && m.issueLanded(p) {
			contained[p.ResultSHA] = true
		}
	}
	if len(contained) == 0 {
		return "none"
	}
	m.issueContainment(b.Repo, contained)
	for _, d := range m.publications {
		if d.Repo == b.Repo && d.Status == model.PublicationDelivered && d.Release != nil && contained[d.Release.CommitSHA] {
			return "released"
		}
	}
	return "landed"
}

func (m *runMemory) issueLanded(p model.Promotion) bool {
	if p.Status != model.PromotionPassed {
		return false
	}
	for _, d := range m.publications {
		if d.Repo == p.Repo && d.PromotionID == p.ID && d.Status == model.PublicationDelivered && d.Ref == p.TargetRef && d.CommitSHA != nil && *d.CommitSHA == p.ResultSHA && d.ObjectSHA == p.ResultSHA {
			return true
		}
	}
	return false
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
	branch := map[string]bool{}
	for _, r := range f.data.runs {
		if r.Repo == q.Repo && r.Ref == q.Ref {
			branch[r.ID] = true
		}
	}
	out := f.data.issueRunActivity(branch)
	for _, p := range f.data.publications {
		if branch[p.RunID] && p.Repo == q.Repo && p.Ref == q.Ref {
			out = append(out, model.IssueActivity{Time: p.CreatedAt, Kind: "push", Summary: "Branch publication", Status: string(p.Status), Actor: p.Actor, RunID: p.RunID})
		}
	}
	out = append(out, f.data.issueEventActivity(q.IssueBranch, branch)...)
	out = append(out, f.data.issueAuditActivity(q.IssueBranch, branch)...)
	out = slices.DeleteFunc(out, func(v model.IssueActivity) bool { return v.Time.Before(q.Since) || v.Time.After(q.Until) })
	slices.SortFunc(out, issueActivityOrder)
	return out[:min(50, len(out))], nil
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
		if p, ok := m.issueAttempt(b, branch, e.PromotionID); ok && e.Kind == string(model.EventPromotionFinished) {
			out = append(out, model.IssueActivity{Time: e.At, Kind: "promote", Summary: "Promotion finished", Status: string(p.Status), Actor: p.Actor, RunID: p.SourceRunID, PromotionID: p.ID})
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
		if p, ok := m.issueAttempt(b, branch, a.ResourceID); ok && a.Action == "promotion.prepare" {
			out = append(out, model.IssueActivity{Time: a.CreatedAt, Kind: "promote", Summary: "Promotion requested", Status: "pending", Actor: a.Actor, RunID: p.SourceRunID, PromotionID: p.ID})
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

// The fake retains the opening facts that the durable store derives from CI
// receipts and reopen audit rows. Edits and passing outcomes do not move them.
type issueDeliveryFloor struct {
	at       time.Time
	sequence int64
	sha      *string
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
	floor := m.issueFloor(issue)
	if issue.Kind == model.IssueCI {
		return floor.beforeCICommit(source)
	}
	if floor.at.Before(issue.CreatedAt) {
		floor.at = issue.CreatedAt
	}
	return source.CreatedAt.After(floor.at)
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

func (m *runMemory) issueFloor(issue model.Issue) issueDeliveryFloor {
	floor, known := m.issueFloors[issue.ID]
	if issue.Kind == model.IssueCI {
		id := issue.CIOpenRunID
		if id == "" && !known {
			id = issue.CIWorkID
		}
		if id != "" {
			r := m.runs[id]
			floor.sequence, floor.sha = r.Sequence, r.CommitSHA
		}
	}
	return floor
}

func (f issueDeliveryFloor) beforeCICommit(source stateport.Run) bool {
	return f.sequence > 0 && source.Sequence > f.sequence && (f.sha == nil || *source.CommitSHA != *f.sha)
}
