package fake

import (
	"context"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (f *Runs) Run(ctx context.Context, id string) (stateport.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "Run", false); err != nil {
		return stateport.Run{}, err
	}
	r, ok := f.data.runs[id]
	if !ok {
		return r, runProblem(publicerr.NotFound)
	}

	r = r.Clone()
	assistStepOutcomes(&r.Assistance)
	if len(r.Assistance.Cycles) > 200 {
		r.Assistance.Cycles = r.Assistance.Cycles[:200]
	}
	r.RunSummary = runSummary(r)
	return r, nil
}

func (f *Runs) RunState(ctx context.Context, id string) (stateport.RunState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "RunState", false); err != nil {
		return stateport.RunState{}, err
	}
	r, ok := f.data.runs[id]
	if !ok {
		return stateport.RunState{}, runProblem(publicerr.NotFound)
	}
	summary := runSummary(r).Clone()
	return stateport.RunState{RunSummary: summary, Revision: r.Revision}, nil
}

func (f *Runs) ResolveRun(ctx context.Context, scope []string, prefix string) (stateport.Run, error) {
	return f.resolveRun(ctx, scope, prefix, false)
}

func (f *Runs) resolveRun(ctx context.Context, scope []string, prefix string, record bool) (stateport.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "ResolveRun", false); err != nil {
		return stateport.Run{}, err
	}
	if prefix == "" {
		return stateport.Run{}, runProblem(publicerr.InvalidInput)
	}
	var out stateport.Run
	count := 0
	for id, r := range f.data.runs {
		if visibleRun(scope, r.Repo) && strings.HasPrefix(id, prefix) {
			if id == prefix {

				return queryProjection(r, record), nil
			}
			out = r
			count++
		}
	}
	if count == 0 {
		return out, runProblem(publicerr.NotFound)
	}
	if count > 1 {
		return out, runProblem(publicerr.Ambiguous)
	}

	return queryProjection(out, record), nil
}

func (f *Runs) LookupRun(ctx context.Context, scope []string, prefix string) (stateport.Run, error) {
	return f.resolveRun(ctx, scope, prefix, true)
}

func queryProjection(r stateport.Run, record bool) stateport.Run {
	r.Assistance = stateport.Run{}.Assistance
	r.DefaultBranchRef = r.DefaultBranch()
	r.RunSummary = runSummary(r)
	if record {
		r.Admission = adviceAdmission(r, r.Origin.AssistRequested)
	}
	return r.Clone()
}

func adviceAdmission(r stateport.Run, assistPlan bool) admissioncontract.PreparedView {
	view := admissioncontract.PreparedView{}
	for _, e := range r.Admission.Plan.Entries {
		if r.Failure != nil && e.Path == r.Failure.Step {
			view.Plan.Entries = append(view.Plan.Entries, admissioncontract.PlanEntry{Path: e.Path, Name: e.Name, HoldRefusal: e.HoldRefusal})
		}
	}
	if assistPlan {
		view.Plan = r.Admission.Plan
	}
	return view
}

func runSummary(r stateport.Run) stepmodel.RunSummary {
	summary := r.RunSummary
	if r.Status == stepmodel.RunPassed {
		if reason := r.Admission.Plan.WithheldReason(); reason != "" {
			summary.DisplayReason = reason
		}
	}
	return summary
}

func (f *Runs) RunByRef(ctx context.Context, scope []string, ref string) (stateport.Run, error) {
	rows, err := f.Runs(ctx, stateport.RunFilter{Repositories: scope, Ref: ref, Limit: 1, SkipResumed: true})
	if err != nil {
		return stateport.Run{}, err
	}
	if len(rows) == 0 {
		return stateport.Run{}, runProblem(publicerr.NotFound)
	}
	return rows[0], nil
}

func (f *Runs) RunByCommit(ctx context.Context, scope []string, prefix string) (stateport.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "RunByCommit", false); err != nil {
		return stateport.Run{}, err
	}
	if !stateport.ValidCommitPrefix(prefix) {
		return stateport.Run{}, runProblem(publicerr.InvalidInput)
	}
	prefix = strings.ToLower(prefix)
	var newest stateport.Run
	commits := map[string]bool{}
	for _, r := range f.data.runs {
		if !commitCandidate(r, scope, prefix) {
			continue
		}
		key := r.ObjectSHA
		if r.CommitSHA != nil {
			key = *r.CommitSHA
		}
		commits[key] = true
		if r.Sequence > newest.Sequence {
			newest = r
		}
	}
	if len(commits) > 1 {
		return newest, runProblem(publicerr.Ambiguous)
	}
	if len(commits) == 0 {
		return newest, runProblem(publicerr.NotFound)
	}

	return queryProjection(newest, false), nil
}

func (f *Runs) Runs(ctx context.Context, q stateport.RunFilter) ([]stateport.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "Runs", false); err != nil {
		return nil, err
	}
	if err := fakeRunFilter(q); err != nil {
		return nil, err
	}
	cursor, err := f.data.cursor(q)
	if err != nil {
		return nil, err
	}
	out := f.data.selectedRuns(q)
	slices.SortFunc(out, func(a, b stateport.Run) int {
		if a.Sequence > b.Sequence {
			return -1
		}
		if a.Sequence < b.Sequence {
			return 1
		}
		return 0
	})
	if q.Newer {
		slices.Reverse(out)
	}
	out = pageRuns(out, q, cursor)
	if q.Newer {
		slices.Reverse(out)
	}
	for i := range out {
		out[i].Assistance = stateport.Run{}.Assistance
		out[i].RunSummary = runSummary(out[i])
		out[i].DefaultBranchRef = out[i].DefaultBranch()
		out[i].Admission = adviceAdmission(out[i], false)
		out[i].Findings = nil
		out[i] = out[i].Clone()
	}
	return out, nil
}

// The caller holds the store lock. Keep raw values until the page is selected;
// discarded histories must not clone admissions or findings.
func (m *runMemory) selectedRuns(q stateport.RunFilter) []stateport.Run {
	out := make([]stateport.Run, 0)
	var current map[string]bool
	if q.CurrentRefs {
		current = m.currentRefIDs()
	}
	latest := make(map[string]stateport.Run)
	for _, r := range m.runs {
		if !selectedRun(r, q) || q.CurrentRefs && !current[r.ID] {
			continue
		}
		if !q.Latest && !q.LatestRepository {
			out = append(out, r)
			continue
		}
		key := r.Repo
		if !q.LatestRepository {
			key += "\x00" + r.Ref
		}
		if r.Sequence > latest[key].Sequence {
			latest[key] = r
		}
	}
	for _, r := range latest {
		out = append(out, r)
	}
	return out
}

func selectedRun(r stateport.Run, q stateport.RunFilter) bool {
	if !visibleRun(q.Repositories, r.Repo) || q.Status != "" && r.Status != q.Status || q.Ref != "" && r.Ref != q.Ref {
		return false
	}
	if !runMetadata(r, q) {
		return false
	}
	if q.CommitSHA != "" && (r.CommitSHA == nil || *r.CommitSHA != q.CommitSHA) {
		return false
	}
	if !runTextMatches(r, q.Query) {
		return false
	}

	return q.RefGlob == "" || stateport.MatchRefGlob(q.RefGlob, r.Ref)
}

func runTextMatches(r stateport.Run, query string) bool {
	if query == "" {
		return true
	}
	commit := ""
	if r.CommitSHA != nil {
		commit = *r.CommitSHA
	}
	query = strings.ToLower(query)
	for _, text := range []string{r.ID, commit, r.Repo, r.Ref} {
		if strings.Contains(strings.ToLower(text), query) {
			return true
		}
	}
	return false
}

// commitCandidate matches a visible run by object or commit prefix; a resumed
// run is never selected by commit.
func commitCandidate(r stateport.Run, scope []string, prefix string) bool {
	if !visibleRun(scope, r.Repo) || r.Origin.Resumed() {
		return false
	}
	return strings.HasPrefix(r.ObjectSHA, prefix) || r.CommitSHA != nil && strings.HasPrefix(*r.CommitSHA, prefix)
}

func skippedRun(r stateport.Run, q stateport.RunFilter) bool {
	return q.SkipResumed && r.Origin.Resumed() || q.SkipReruns && r.Origin.RerunOf != ""
}

func pageRuns(rows []stateport.Run, q stateport.RunFilter, cursor int64) []stateport.Run {
	out := make([]stateport.Run, 0)
	for _, r := range rows {
		if cursor > 0 && (!q.Newer && r.Sequence >= cursor || q.Newer && r.Sequence <= cursor) {
			continue
		}
		out = append(out, r)
		if len(out) == q.Limit {
			break
		}
	}
	return out
}

func fakeRunFilter(q stateport.RunFilter) error {
	if q.Limit < 1 || q.Limit > stateport.RunPageLimit || q.Before < 0 || q.Status != "" && !q.Status.Valid() {
		return runProblem(publicerr.InvalidInput)
	}
	if q.Trigger != "" && !q.Trigger.Valid() {
		return publicerr.New(publicerr.InvalidInput, "run trigger is invalid", "Select a valid run trigger.", nil)
	}
	if strings.IndexByte(q.Cursor, 0) >= 0 {
		return runProblem(publicerr.InvalidInput)
	}
	if q.RefGlob != "" && !stateport.ValidRefGlob(q.RefGlob) {
		return runProblem(publicerr.InvalidInput)
	}
	return nil
}

func runMetadata(r stateport.Run, q stateport.RunFilter) bool {
	if q.HoldCandidatesOnly && !r.HoldCandidate() {
		return false
	}
	if q.HoldFinishedSince != nil && !r.WithinHoldWindow(*q.HoldFinishedSince) {
		return false
	}
	if q.Actor != "" && r.Origin.Actor != q.Actor || q.Trigger != "" && r.Origin.Trigger != q.Trigger || skippedRun(r, q) || !runWindow(r, q) {
		return false
	}
	return true
}

func (m *runMemory) cursor(q stateport.RunFilter) (int64, error) {
	cursor := q.Before
	if q.Cursor == "" {
		return cursor, nil
	}
	r, ok := m.runs[q.Cursor]
	if !ok || !visibleRun(q.Repositories, r.Repo) {
		return 0, runProblem(publicerr.NotFound)
	}
	if cursor == 0 || r.Sequence < cursor {
		cursor = r.Sequence
	}
	return cursor, nil
}

func runWindow(r stateport.Run, q stateport.RunFilter) bool {
	return (q.Since.IsZero() || !r.CreatedAt.Before(q.Since)) && (q.Until == nil || r.CreatedAt.Before(*q.Until)) && (!q.Active || r.Status == stepmodel.RunQueued || r.Status == stepmodel.RunRunning)
}

func (m *runMemory) currentRefIDs() map[string]bool {
	latest := map[string]stateport.Run{}
	for _, r := range m.runs {
		key := r.Repo + "\x00" + r.Ref
		if m.deletedBranches[key] {
			continue
		}
		if r.Sequence > latest[key].Sequence {
			latest[key] = r
		}
	}
	ids := map[string]bool{}
	for _, r := range latest {
		ids[r.ID] = true
	}
	return ids
}
