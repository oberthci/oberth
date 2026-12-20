package service_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNextForgeBudgetAcrossReads(t *testing.T) {
	for _, lookup := range []string{"promotion", "default", "rerun"} {
		for _, mode := range []string{"stall", "error", "fast"} {
			for _, reader := range []string{"run_get", "run_list", "latest", "repo_list", "run_wait"} {
				if lookup == "default" && reader == "repo_list" {
					continue // Repository branch counts have their own default lookup.
				}
				t.Run(lookup+"/"+mode+"/"+reader, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) { checkNextForgeRead(t, lookup, mode, reader) })
				})
			}
		}
	}
}

func checkNextForgeRead(t *testing.T, lookup, mode, reader string) {
	t.Helper()
	f := nextForgeFixture(t, lookup)
	if reader == "repo_list" {
		repoDefaultTopic(f)
	}
	reads := installNextForge(f, lookup, mode)
	// A stalled forge outlives the advice budget, but must not consume this request.
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	started := nextBudgetTime()
	rows, err := nextBudgetRead(ctx, f, reader)
	elapsed := nextBudgetTime().Sub(started)
	if err != nil || len(rows) == 0 {
		t.Fatalf("read lost runs after %s: %v", elapsed, err)
	}
	if elapsed > gitport.CachedHeadWait+100*time.Millisecond || ctx.Err() != nil {
		t.Fatalf("advice consumed read budget: elapsed=%s request=%v", elapsed, ctx.Err())
	}
	requireNextPageOrder(t, reader, rows)
	wantReads := 1
	if reader == "run_list" || reader == "latest" || reader == "repo_list" {
		wantReads = 0
		mode = "offline"
	}
	requireNextBudgetAdvice(t, rows, lookup, mode)
	if *reads != wantReads {
		t.Fatalf("one repository/ref lookup per read: got %d", *reads)
	}
	t.Logf("rows=%d forge_calls=%d elapsed=%s request_alive=%t", len(rows), *reads, elapsed, ctx.Err() == nil)
}

func nextForgeFixture(t *testing.T, lookup string) *fixture {
	t.Helper()
	f := setup(t)
	seedNextPolicyRows(f, repository, 0)
	if lookup != "promotion" {
		rows, err := f.store.native.Runs(t.Context(), stateport.RunFilter{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if lookup == "default" {
				r.Status = stepmodel.RunFailed
				r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
			} else {
				r.Origin.ResumedFrom = resumedID
			}
			f.store.native.SeedRun(r)
		}
	}
	return f
}

func requireNextBudgetAdvice(t *testing.T, rows []stepmodel.RunSummary, lookup, mode string) {
	t.Helper()
	for _, row := range rows {
		expected := "oberth log " + row.ID
		if mode == "fast" {
			switch lookup {
			case "promotion":
				expected = "oberth promote " + head
			case "default":
				expected = "git push oberth HEAD # run_resume " + row.ID
			case "rerun":
				expected = "oberth run rerun " + row.ID
			}
		}
		if lookup == "default" && row.ID != "00000000000000000000000000000003" {
			expected = "oberth run get 00000000000000000000000000000003 # newer run"
		}
		requireNextAdvice(t, row, expected)
	}
}

func nextBudgetTime() time.Time {
	return time.Now() //nolint:forbidigo // Measure context deadlines; synctest virtualizes this clock in fake-I/O tests.
}

// The fake forge either finishes promptly, errors, or waits beyond the budget.
func installNextForge(f *fixture, lookup, mode string) *int {
	reads := new(int)
	wait := func(ctx context.Context) error {
		*reads++
		switch mode {
		case "stall":
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Second):
			}
		case "error":
			return fmt.Errorf("fixture forge unavailable")
		}
		return nil
	}
	switch lookup {
	case "promotion":
		f.source.File = func(ctx context.Context, _, _ string) (gitport.Ref, gitport.File, error) {
			if err := wait(ctx); err != nil {
				return gitport.Ref{}, gitport.File{}, err
			}
			return nextPolicyReply("allow")
		}
	case "default":
		f.source.Default = func(ctx context.Context, _ string) (string, error) {
			return "refs/heads/main", wait(ctx)
		}
	case "rerun":
		f.git.Resolve = func(ctx context.Context, _, ref string) (gitport.Ref, error) {
			return gitport.Ref{Name: ref, ObjectSHA: head, CommitSHA: head}, wait(ctx)
		}
	}
	return reads
}

func nextBudgetRead(ctx context.Context, f *fixture, reader string) ([]stepmodel.RunSummary, error) {
	switch reader {
	case "run_get":
		r, err := f.s.RunGet(ctx, caller(), viewQuery{ID: runID})
		return []stepmodel.RunSummary{r.RunSummary}, err
	case "run_list", "latest":
		page, err := f.s.RunList(ctx, caller(), viewQuery{Repo: repository, Limit: 100, Latest: reader == "latest"})
		rows := make([]stepmodel.RunSummary, len(page.Runs))
		for i, r := range page.Runs {
			rows[i] = r.RunSummary
		}
		return rows, err
	case "repo_list":
		repos, err := f.s.Repos(ctx, caller())
		var rows []stepmodel.RunSummary
		for _, repo := range repos {
			if repo.LatestRun != nil {
				rows = append(rows, *repo.LatestRun)
			}
		}
		return rows, err
	default:
		out, err := f.s.RunWait(ctx, caller(), viewQuery{ID: runID}, 0)
		if out.Run == nil {
			return nil, err
		}
		return []stepmodel.RunSummary{*out.Run}, err
	}
}

func TestNextForgeBudgetReservesShortRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		seedNextPolicyRows(f, repository, 0)
		installNextForge(f, "promotion", "stall")
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := nextBudgetTime()
		rows, err := nextBudgetRead(ctx, f, "run_get")
		if err != nil || ctx.Err() != nil || nextBudgetTime().Sub(start) >= time.Second {
			t.Fatal("advice exhausted short request", err, ctx.Err())
		}
		requireNextAdvice(t, rows[0], "oberth log "+runID)
		t.Logf("one-second request returned in %s", nextBudgetTime().Sub(start))
	})
}

func TestNextRerunCacheKeepsRepositoryAndRefScope(t *testing.T) {
	f, other := nextRerunScopeFixture(t)
	calls := map[string]int{}
	f.git.Resolve = func(_ context.Context, repo, ref string) (gitport.Ref, error) {
		calls[repo+" "+ref]++
		sha := head
		if strings.HasSuffix(ref, "/other") || repo == other {
			sha = strings.Repeat("b", 40)
		}
		return gitport.Ref{Name: ref, ObjectSHA: sha, CommitSHA: sha}, nil
	}
	for range 2 {
		page, err := f.s.RunList(t.Context(), caller(), viewQuery{Limit: 100})
		if err != nil || len(page.Runs) != 4 {
			t.Fatal(page, err)
		}
		for _, row := range page.Runs {
			want := "oberth log " + row.ID
			requireNextAdvice(t, row.RunSummary, want)
		}
	}
	if len(calls) != 0 {
		t.Fatal("list read forge", calls)
	}
	checkNextRerunDetailScope(t, f, other, calls)
}

func checkNextRerunDetailScope(t *testing.T, f *fixture, other string, calls map[string]int) {
	rows, err := f.store.native.Runs(t.Context(), stateport.RunFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		for _, row := range rows {
			got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: row.ID})
			if err != nil {
				t.Fatal(err)
			}
			want := "oberth run rerun " + row.ID
			if strings.HasSuffix(row.Ref, "/other") || row.Repo == other {
				want = "oberth log " + row.ID
			}
			requireNextAdvice(t, got.RunSummary, want)
		}
	}
	if calls[repository+" refs/heads/topic"] != 1 || calls[repository+" refs/heads/other"] != 1 || calls[other+" refs/heads/topic"] != 1 {
		t.Fatal("cache crossed repository or ref scope", calls)
	}
}

func nextRerunScopeFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f := setup(t)
	seedNextPolicyRows(f, repository, 0)
	rows, err := f.store.native.Runs(t.Context(), stateport.RunFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range rows {
		r.Origin.ResumedFrom = resumedID
		if i == 0 {
			r.Ref = "refs/heads/other"
		}
		f.store.native.SeedRun(r)
	}
	other := "origin/team/other"
	f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "origin", Name: "other", Canonical: other})
	r := rows[0].Clone()
	r.ID, r.Repo, r.Ref, r.Origin.ResumedFrom = strings.Repeat("d", 32), other, "refs/heads/topic", resumedID
	f.store.native.SeedRun(r)
	return f, other
}

func requireNextPageOrder(t *testing.T, reader string, rows []stepmodel.RunSummary) {
	t.Helper()
	if reader == "run_list" {
		want := []string{fmt.Sprintf("%032x", 3), fmt.Sprintf("%032x", 2), runID}
		if len(rows) != len(want) {
			t.Fatal("lost page rows", rows)
		}
		for i, row := range rows {
			if row.ID != want[i] {
				t.Fatal("unexpected page order", rows)
			}
		}
	}
}

// A page of finished runs is one read: a stalled forge costs it one budget.
func TestOwnedEventPageSharesOneAdviceBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := nextForgeFixture(t, "rerun")
		rows, err := f.store.native.Runs(t.Context(), stateport.RunFilter{Limit: 100})
		if err != nil || len(rows) != 3 {
			t.Fatal(len(rows), err)
		}
		var events []stateport.EventWrite
		for i, r := range rows {
			r.Ref = fmt.Sprintf("refs/heads/topic-%d", i)
			f.store.native.SeedRun(r)
			events = append(events, stateport.EventWrite{Event: model.AgentEvent{Kind: "run.finished", Repo: repository, RunID: r.ID}, Dedupe: r.ID})
		}
		if err := f.store.RecordEvents(t.Context(), events); err != nil {
			t.Fatal(err)
		}
		installNextForge(f, "rerun", "stall")
		started := nextBudgetTime()
		page, err := f.s.EventsSince(t.Context(), caller(), eventsInput{Own: true})
		elapsed := nextBudgetTime().Sub(started)
		if err != nil || len(page.Events) != len(rows) {
			t.Fatal(page, err)
		}
		if elapsed > gitport.CachedHeadWait+100*time.Millisecond {
			t.Fatalf("%d finished events spent %s on advice", len(page.Events), elapsed)
		}
	})
}

// The next command is one decision. The detail line of a resumed pass must not
// name another one, least of all a rerun that this caller may not start.
func TestResumedPassDetailNamesNoSecondNextCommand(t *testing.T) {
	f := nextForgeFixture(t, "rerun")
	f.git.Resolve = func(context.Context, string, string) (gitport.Ref, error) {
		return gitport.Ref{ObjectSHA: strings.Repeat("d", 40), CommitSHA: strings.Repeat("d", 40)}, nil
	}
	run, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, run.RunSummary, "oberth log "+runID)
	if !strings.Contains(run.Detail, "steps carried") || strings.Contains(run.Detail, "next:") {
		t.Fatalf("detail of a moved branch: %q", run.Detail)
	}
}
