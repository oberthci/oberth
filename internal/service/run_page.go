package service

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) runListPage(ctx context.Context, a actor.Actor, f stateport.RunListFilter) (apicontract.RunPage, error) {
	f.ProjectText = func(raw stepmodel.RunSummary, uid string) (string, string) {
		v := summary(raw, a.Admin, uid)
		return v.DisplayReason, v.Detail
	}
	snapshots := map[string]holdSnapshot{}
	cutoff := s.liveRunCutoff()
	result, err := s.c.Runs.ReadRunList(ctx, f, &cutoff, func(r stateport.Run) bool {
		if !r.HoldCandidate() {
			delete(snapshots, r.ID)
			return false
		}
		live := s.listedHolds(ctx, r)
		snapshots[r.ID] = live
		return live.present()
	})
	page := apicontract.RunPage{Runs: []apicontract.RunRecord{}, Counts: result.Counts, Suggestions: result.Suggestions, ServerTime: s.c.Now(), Total: result.Total, Offset: result.Offset}
	if err != nil {
		return page, err
	}
	for _, r := range result.Runs {
		r.Steps = nil
		r.NextStepOffset = nil
		live := snapshots[r.ID]
		if !r.WithinRunListHoldScope(&cutoff) {
			live = holdSnapshot{}
		}
		record, err := s.record(ctx, a, r, runRecordOptions{holds: &live})
		if err != nil {
			return page, err
		}
		record.Patched = r.Status == "passed" && r.Patched
		page.Runs = append(page.Runs, record)
	}
	runPageCursors(&page)
	return page, nil
}

func runPageCursors(page *apicontract.RunPage) {
	if len(page.Runs) == 0 {
		return
	}
	if page.Offset > 0 {
		page.NextAfter = page.Runs[0].ID
	}
	if page.Offset+len(page.Runs) < page.Total {
		page.NextCursor = page.Runs[len(page.Runs)-1].ID
	}
}

func runPageSelectors(q runQuery) error {
	if q.Before != "" && q.After != "" {
		return bad("after")
	}
	for _, cursor := range []struct{ name, value string }{{"before", q.Before}, {"after", q.After}} {
		if cursor.value != "" && !validRunID(cursor.value) {
			return bad(cursor.name)
		}
	}
	return nil
}

func (s *Service) listFilter(ctx context.Context, a actor.Actor, q runQuery) (stateport.RunListFilter, error) {
	f := stateport.RunListFilter{
		RunFilter: stateport.RunFilter{CurrentRefs: q.Latest, Cursor: q.Before, Ref: q.Ref, RefGlob: q.RefGlob, Status: q.Status, Latest: q.Latest, Limit: pageLimit(q.Limit, 50)},
		View:      q.ListView, Branch: q.Branch, Agent: q.Agent, Words: q.Query,
	}
	if err := runListSelectors(q, &f); err != nil {
		return stateport.RunListFilter{}, err
	}
	base := q
	base.Repo, base.Repos = "", nil
	scope, err := s.listRepositories(ctx, a, base)
	if err != nil {
		return stateport.RunListFilter{}, err
	}
	selected, err := s.selectedRepositories(ctx, a, scope, q)
	if err != nil {
		return stateport.RunListFilter{}, err
	}
	f.Repositories = scope
	if q.Repo != "" || len(q.Repos) != 0 {
		f.SelectedRepos = selected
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
	if q.Upstreams == nil {
		return scope, nil
	}
	if len(q.Upstreams) == 0 {
		return []string{}, nil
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

func runListSelectors(q runQuery, f *stateport.RunListFilter) error {
	if err := runPageSelectors(q); err != nil {
		return err
	}
	if q.Status != "" && !q.Status.Valid() {
		return bad("status")
	}
	if !stateport.ValidRefGlob(q.RefGlob) {
		return bad("ref_glob")
	}
	since, err := runTimeBound(q.Since, "since")
	if err != nil {
		return err
	}
	if q.ListView == "failed-today" || q.ListView == "passed-today" {
		if q.Since == "" {
			return bad("since")
		}
		f.TodaySince = since
		return nil
	}
	f.Since = since
	f.TodaySince, err = runTimeBound(q.WebTodayStart, "Oberth-Web-Today-Start")
	return err
}
