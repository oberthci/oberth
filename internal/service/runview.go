package service

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type runQuery struct {
	HoldEndCursor                 int64
	ListView, Branch, Agent       string
	AfterHolds                    []string
	Repos                         []string
	Since                         string
	StepView                      string
	Active                        bool
	Repo, ID, SHA, Ref, Action    string
	Offset, Limit                 int
	Helpers                       bool
	View                          bool
	Before, After, RefGlob, Query string
	Status                        stepmodel.RunStatus
	Latest, Own, Held             bool
	Until                         string
	AssistAfter                   int64
	AssistLimit                   int
	Trigger                       model.RunTrigger
	Upstreams                     []string
}

// PrepareRunGet authorizes and resolves before transport opens a stream.
func (s *Service) prepareRunGet(ctx context.Context, a actor.Actor, q runQuery) (func(context.Context) (apicontract.RunRecord, error), error) {
	a, err := s.allow(ctx, a, "run_get")
	if err != nil {
		return nil, err
	}
	q.View = true
	_, err = s.resolveRun(ctx, a, q)
	if err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (apicontract.RunRecord, error) {
		return authorizedRead(ctx, s, readAuthority{a, "run_get"}, func(ctx context.Context, a actor.Actor) (apicontract.RunRecord, error) {
			r, err := s.resolveRun(ctx, a, q)
			if err != nil {
				return apicontract.RunRecord{}, err
			}
			return s.runView(ctx, a, r, q)
		})
	}), nil
}

func (s *Service) runView(ctx context.Context, a actor.Actor, r stateport.Run, q runQuery) (apicontract.RunRecord, error) {
	steps, err := s.c.Runs.Steps(ctx, r.ID)
	if err != nil {
		return apicontract.RunRecord{}, err
	}
	runStepDetails(steps, q.Helpers)
	// The complete projection determines live hold status and run facts once.
	r.Steps = steps
	record, err := s.record(ctx, a, r, runRecordOptions{detail: true, full: q.Helpers})
	if err != nil {
		return record, err
	}
	record.PageSteps(q.StepView, q.Offset, pageLimit(q.Limit, 100))
	if err = s.cyclePage(ctx, r, q, &record); err != nil {
		return apicontract.RunRecord{}, err
	}
	if r.Status == stepmodel.RunFailed {
		record.Advisory = failedRunAdvice(r, record.HoldCounts, record.Next)
	}
	r.Steps = record.Steps
	value, err := s.readTiming(ctx, &r)
	if err != nil {
		return record, err
	}
	if s.c.Timing != nil {
		projectTiming(value, r.Origin.NativeUID(), &record.RunSummary)
	}
	usage, err := s.c.Logs.Usage(ctx, r)
	if err != nil {
		return record, err
	}
	if err = s.runRecordIssues(ctx, a, r, &record); err != nil {
		return record, err
	}
	record.UnarmedSteps = unarmedSteps(r)
	record.LogUsage = &usage
	return record, nil
}

func (s *Service) runRecordIssues(ctx context.Context, a actor.Actor, r stateport.Run, record *apicontract.RunRecord) error {
	if s.c.People.Issues == nil || !strings.HasPrefix(r.Ref, "refs/heads/") {
		return nil
	}
	reader, err := s.peopleAllow(ctx, a, "issue_list")
	if err != nil {
		return nil
	}
	issues, err := s.c.People.Issues.RunIssues(ctx, issueReadScope(reader), stateport.IssueBranch{Repo: r.Repo, Ref: r.Ref})
	if err != nil {
		return err
	}
	for _, issue := range issues {
		record.Issues = append(record.Issues, apicontract.RunIssue{ID: issue.ID, Title: issue.Title, ShortTitle: issue.ShortTitle})
	}
	return nil
}

func runStepDetails(steps []stepmodel.RunStep, helpers bool) {
	for i := range steps {
		if steps[i].DisplayReason == string(steps[i].Status) || steps[i].DisplayReason == "step "+string(steps[i].Status) {
			steps[i].DisplayReason = ""
		}
		if steps[i].Status == stepmodel.StepUnknown && steps[i].DisplayReason == "" {
			steps[i].DisplayReason = reasonUnknown
		}
		if !helpers {
			steps[i].Logs = slices.DeleteFunc(steps[i].Logs, nativeHelper)
		}
	}
}

type runRecordOptions struct {
	holds  *holdSnapshot // Reuse a held list's already observed candidates.
	detail bool          // Frozen evidence belongs to run_get only.
	full   bool          // Step-name lists belong to run_get view full.
}

// record shows a resolved run with a header selected from the bound hold snapshot.
// Callers pass only runs already resolved inside the caller's repository scope.
func (s *Service) record(ctx context.Context, a actor.Actor, r stateport.Run, options runRecordOptions) (apicontract.RunRecord, error) {
	live, err := s.recordHolds(ctx, a, r, options.holds)
	if err != nil {
		return apicontract.RunRecord{}, err
	}
	hideSteps := r.Steps == nil
	named, err := s.holdNameSteps(ctx, r, live)
	if err != nil {
		return apicontract.RunRecord{}, err
	}
	r = r.Clone()
	bindNativeReferences(&r)
	options.holds = &live
	v, err := s.boundViewWithHolds(ctx, a, r, options)
	if err != nil {
		return apicontract.RunRecord{}, err
	}
	unknown, _, _ := summarizeHoldSnapshot(r.ID, r.Steps, live)
	record := apicontract.RunRecord{Held: live.present(), Holds: slices.DeleteFunc(live.holds, func(h model.LiveHold) bool {
		return omittedReleasedHold(h) || !holdSummaryBinding(r.ID, r.Steps, h)
	}), RunSummary: v, Advisory: resourceWaitAdvisory(v, s.c.Now()), RunCause: r.Origin.RunCause, SelectedFile: r.Origin.RequestedFile, Findings: advisoryFindings(r.Findings)}
	if options.detail && r.Origin.HasAssistance() {
		record.AssistanceExclusion = r.Origin.AssistanceExclusion
	}
	nameRecordHolds(named, &record, unknown, hideSteps)
	nameRootRecord(r, &record)
	return record, nil
}

func advisoryFindings(findings []admissioncontract.Finding) []apicontract.Finding {
	var out []apicontract.Finding
	for _, f := range findings {
		if f.Advisory {
			out = append(out, apicontract.Finding{Advisory: true, Path: f.Path, Code: f.Code, Reason: f.Reason, Remedy: f.Remedy, Command: f.Command})
		}
	}
	return out
}

func (s *Service) listFilter(ctx context.Context, a actor.Actor, q runQuery) (stateport.RunListFilter, error) {
	if err := runPageSelectors(q); err != nil {
		return stateport.RunListFilter{}, err
	}
	if q.Status != "" && !q.Status.Valid() {
		return stateport.RunListFilter{}, bad("status")
	}
	if !stateport.ValidRefGlob(q.RefGlob) {
		return stateport.RunListFilter{}, bad("ref_glob")
	}
	base := q
	base.Repo, base.Repos = "", nil
	scope, err := s.listRepositories(ctx, a, base)
	if err != nil {
		return stateport.RunListFilter{}, err
	}
	since, err := runTimeBound(q.Since, "since")
	if err != nil {
		return stateport.RunListFilter{}, err
	}
	selected, err := s.selectedRepositories(ctx, a, scope, q)
	if err != nil {
		return stateport.RunListFilter{}, err
	}
	if q.Repo == "" && len(q.Repos) == 0 {
		selected = nil
	}
	f := stateport.RunListFilter{RunFilter: stateport.RunFilter{CurrentRefs: q.Latest, Repositories: scope, Cursor: q.Before, Ref: q.Ref, RefGlob: q.RefGlob, Status: q.Status, Latest: q.Latest, Limit: pageLimit(q.Limit, 50)}, SelectedRepos: selected, TodaySince: since, View: q.ListView, Branch: q.Branch, Agent: q.Agent, Words: q.Query}
	if f.View == "failed-today" || f.View == "passed-today" {
		if q.Since == "" {
			return stateport.RunListFilter{}, bad("since")
		}
	}
	if q.After != "" {
		f.Cursor = q.After
		f.Newer = true
	}
	if q.Own {
		f.Actor = a.Identity
	}
	return f, nil
}

// listRepositories is a run list's repository scope: the caller's, narrowed to
// the selected repository and to the selected upstreams.
func (s *Service) listRepositories(ctx context.Context, a actor.Actor, q runQuery) ([]string, error) {
	scope, err := s.repositoryScope(ctx, a)
	if err != nil {
		return nil, err
	}
	scope, err = s.selectedRepositories(ctx, a, scope, q)
	if err != nil {
		return nil, err
	}
	if len(q.Upstreams) == 0 {
		return scope, nil
	}
	names, err := s.upstreamRepositories(ctx, a, q.Upstreams)
	if err != nil {
		return nil, err
	}
	return within(scope, names), nil
}

// within narrows a repository scope (nil means every repository) to names;
// the result is never nil, so an empty intersection reads an empty page.
func within(scope, names []string) []string {
	out := []string{}
	for _, name := range names {
		if scope == nil || slices.Contains(scope, name) {
			out = append(out, name)
		}
	}
	return out
}
func (s *Service) prepareRunList(ctx context.Context, a actor.Actor, q runQuery) (func(context.Context) (apicontract.RunPage, error), error) {
	a, err := s.allow(ctx, a, "run_list")
	if err != nil {
		return nil, err
	}
	_, err = s.listFilter(ctx, a, q)
	if err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (apicontract.RunPage, error) {
		return authorizedRead(ctx, s, readAuthority{a, "run_list"}, func(ctx context.Context, a actor.Actor) (apicontract.RunPage, error) {
			ctx.Value(nextReadKey{}).(*nextRead).durableOnly = true
			f, err := s.listFilter(ctx, a, q)
			if err != nil {
				return apicontract.RunPage{}, err
			}
			return s.runListPage(ctx, a, f)
		})
	}), nil
}

func (s *Service) prepareStatus(ctx context.Context, a actor.Actor, q runQuery) (func(context.Context) (stepmodel.RunSummary, error), error) {
	q.Action = "commit_status"
	a, err := s.allow(ctx, a, "commit_status")
	if err != nil {
		return nil, err
	}
	selected, err := s.commitQuery(ctx, a, q)
	if err != nil {
		return nil, err
	}
	_, err = s.commitRun(ctx, a, selected)
	if err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (stepmodel.RunSummary, error) {
		return authorizedRead(ctx, s, readAuthority{a, "commit_status"}, func(ctx context.Context, a actor.Actor) (stepmodel.RunSummary, error) {
			selected, err := s.commitQuery(ctx, a, q)
			if err != nil {
				return stepmodel.RunSummary{}, err
			}
			r, err := s.commitRun(ctx, a, selected)
			if err != nil {
				return stepmodel.RunSummary{}, err
			}
			return s.view(ctx, a, r)
		})
	}), nil
}

func (s *Service) repos(ctx context.Context, a actor.Actor, scope []string, options apicontract.RepoListArgs) ([]apicontract.Repository, error) {
	out := []apicontract.Repository{}
	q := stateport.CatalogFilter{Repositories: scope, Limit: stateport.RunPageLimit, IncludeArchived: true}
	for {
		rows, err := s.c.Catalog.Repositories(ctx, q)
		if err != nil {
			return nil, err
		}
		page, err := s.repoViews(ctx, a, selectArchivedRepositories(rows, options.Archived), options)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if len(rows) < q.Limit {
			return out, nil
		}
		q.Before = rows[len(rows)-1].ID
	}
}

func (s *Service) repoViews(ctx context.Context, a actor.Actor, repos []stateport.Repository, options apicontract.RepoListArgs) ([]apicontract.Repository, error) {
	if options.NamesOnly {
		out := make([]apicontract.Repository, 0, len(repos))
		for _, r := range repos {
			out = append(out, apicontract.Repository{Repo: r.Canonical, Archived: r.Archived})
		}
		return out, nil
	}
	if len(repos) == 0 {
		return []apicontract.Repository{}, nil
	}
	out := make([]apicontract.Repository, len(repos))
	for i, r := range repos {
		out[i] = apicontract.Repository{Repo: r.Canonical, Archived: r.Archived}
	}

	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i := range out {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return nil, ctx.Err()
		}
		wg.Add(1)
		go func() { defer wg.Done(); defer func() { <-slots }(); s.branchCount(ctx, &out[i]) }()
	}
	wg.Wait()
	out, err := s.runFacts(ctx, a, out, options.RecentRuns)
	if err != nil {
		return nil, err
	}
	if s.c.People.Administration != nil {
		for i, r := range repos {
			identity, err := s.c.People.Administration.RepositoryIdentity(ctx, r, "")
			if err != nil {
				// Keep repository facts visible without exposing private paths,
				// key bytes, or an unverified fingerprint from the failed read.
				out[i].SSHIdentity = &apicontract.RepositoryIdentity{
					DisplayReason: reasonRepoIdentity,
					Remedy:        "Ask an administrator to inspect the repository key, then rotate or remove it and verify forge access.",
				}
				continue
			}
			out[i].SSHIdentity = &apicontract.RepositoryIdentity{Source: identity.Source, Fingerprint: identity.Fingerprint}
		}
	}
	return s.withRepositoryReasons(ctx, out, options.RecentRuns)
}

// runFacts gives each repository its latest default-branch run and its newest
// runs on any branch or tag, from one strip read per page under the names already
// narrowed to the caller's scope, as for the run list. Without the strip it reads
// only the newest run, for the idle reason. A repository without runs has an empty list.
func (s *Service) runFacts(ctx context.Context, a actor.Actor, repos []apicontract.Repository, wanted bool) ([]apicontract.Repository, error) {
	latest, err := s.defaultRuns(ctx, repos)
	if err != nil {
		return nil, err
	}
	scope := make([]string, len(repos))
	for i, r := range repos {
		scope[i] = r.Repo
	}
	limit := 1
	if wanted {
		limit = stateport.RecentRunLimit
	}
	recent, err := s.c.Runs.RecentRuns(ctx, scope, limit)
	if err != nil {
		return nil, err
	}
	for i, r := range repos {
		v := &repos[i]
		var latestMark stateport.RunMark
		v.RecentRuns = recent[r.Repo]
		if v.RecentRuns == nil {
			v.RecentRuns = []stateport.RunMark{}
		}
		for _, run := range latest {
			if run.Repo != r.Repo {
				continue
			}
			latest, err := s.view(ctx, a, run)
			if err != nil {
				return nil, err
			}
			v.LatestRun = &latest
			latestMark = stateport.RunMark{ID: run.ID, Ref: run.Ref, Status: latest.Status, CreatedAt: latest.CreatedAt, Origin: run.Origin, DisplayReason: latest.DisplayReason}
			break
		}
		v.RecentRuns = repositoryMarks(v.RecentRuns, latestMark)
	}
	return repos, nil
}

// defaultRuns groups equal default refs into bounded store reads.
func (s *Service) defaultRuns(ctx context.Context, repos []apicontract.Repository) ([]stateport.Run, error) {
	defaults := map[string][]string{}
	for _, r := range repos {
		if r.DefaultBranch != "" {
			defaults[r.DefaultBranch] = append(defaults[r.DefaultBranch], r.Repo)
		}
	}
	var latest []stateport.Run
	for ref, names := range defaults {
		rows, err := s.c.Runs.Runs(ctx, stateport.RunFilter{Repositories: names, Ref: ref, CurrentRefs: true, LatestRepository: true, Limit: stateport.RunPageLimit})
		if err != nil {
			return nil, err
		}
		latest = append(latest, rows...)
	}
	return latest, nil
}

// repositoryMarks uses the latest-cell snapshot for that run's bar and keeps
// the qualifications that distinguish a pass in the strip.
func repositoryMarks(marks []stateport.RunMark, latest stateport.RunMark) []stateport.RunMark {
	for i := range marks {
		if latest.ID != "" && marks[i].ID == latest.ID {
			marks[i] = latest
		}
		if reason := marks[i].DisplayReason; reason != admissioncontract.CredentialWithheldReason && reason != admissioncontract.CredentialUnverifiedReason {
			marks[i].DisplayReason = ""
		}
		if reason := notEvidence(marks[i].Origin, marks[i].Status); reason != "" {
			marks[i].DisplayReason = reason
		}
	}
	return marks
}

func (s *Service) branchCount(ctx context.Context, v *apicontract.Repository) {
	read, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	defaultRef, err := s.c.Source.DefaultBranch(read, v.Repo)
	if err != nil {
		return
	}
	v.DefaultBranch = defaultRef
	refs, err := s.c.Git.ListRefs(read, v.Repo)
	if err != nil {
		return
	}
	n := 0
	for _, r := range refs {
		if strings.HasPrefix(r.Name, "refs/heads/") {
			n++
		}
	}
	v.BranchCount = &n
}
func pageLimit(n, def int) int {
	if n == 0 {
		return def
	}
	return n
}
func nativeHelper(l stepmodel.LogSelector) bool {
	return l.Container == "wait" || l.Container == "init" || l.Container == "oberth-executor-token" || strings.HasPrefix(l.Container, "init-artifact-")
}

// selectedRepositories resolves every member through the single-repository boundary,
// then intersects the selection with the caller's existing scope.
func (s *Service) selectedRepositories(ctx context.Context, a actor.Actor, scope []string, q runQuery) ([]string, error) {
	repos := q.Repos
	if len(repos) > 32 {
		return nil, bad("repos")
	}
	if q.Repo != "" {
		repos = []string{q.Repo}
	}
	if len(repos) == 0 {
		return scope, nil
	}
	names := []string{}
	for _, name := range repos {
		r, err := s.resolveRepo(ctx, a, name)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(names, r.Canonical) {
			names = append(names, r.Canonical)
		}
	}
	return within(scope, names), nil
}
