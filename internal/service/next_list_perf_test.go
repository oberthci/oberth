package service_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNextListsNeverReadForge(t *testing.T) {
	for _, lookup := range []string{"promotion", "rerun"} {
		for _, reader := range []string{"run_list", "latest", "repo_list"} {
			t.Run(lookup+"/"+reader, func(t *testing.T) { checkNextListForge(t, lookup, reader) })
		}
	}
}

func checkNextListForge(t *testing.T, lookup, reader string) {
	t.Helper()
	f := nextForgeFixture(t, lookup)
	if reader == "repo_list" {
		repoDefaultTopic(f)
	}
	calls := installNextForge(f, lookup, "fast")
	for range 2 {
		rows, err := nextBudgetRead(t.Context(), f, reader)
		if err != nil || len(rows) == 0 {
			t.Fatal(rows, err)
		}
		if *calls != 0 {
			t.Fatalf("list read made %d forge calls", *calls)
		}
		for _, row := range rows {
			requireNextAdvice(t, row, "oberth log "+row.ID)
		}
	}
}

func TestNextRunList200HasNoForgeLatency(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		r := f.seed(stepmodel.RunPassed)
		nextSnapshot(&r)
		f.store.native.SeedRun(r)
		for i := range 199 {
			r.ID = fmt.Sprintf("%032x", i+1)
			f.store.native.SeedRun(r)
		}
		calls := 0
		f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
			calls++
			<-time.After(1500 * time.Millisecond)
			return nextPolicyReply("allow")
		}
		f.git.Resolve = func(_ context.Context, _, ref string) (gitport.Ref, error) {
			calls++
			<-time.After(1500 * time.Millisecond)
			return gitport.Ref{Name: ref, ObjectSHA: head, CommitSHA: head}, nil
		}
		start := nextBudgetTime()
		page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: repository, Limit: 200})
		elapsed := nextBudgetTime().Sub(start)
		if err != nil || len(page.Runs) != 200 {
			t.Fatal(len(page.Runs), err)
		}
		if elapsed >= 100*time.Millisecond || calls != 0 {
			t.Fatalf("200 runs: elapsed=%s forge_calls=%d", elapsed, calls)
		}
		for i, row := range page.Runs {
			want := fmt.Sprintf("%032x", 199-i)
			if i == 199 {
				want = runID
			}
			if row.ID != want {
				t.Fatal("page order", row.ID)
			}
		}
		t.Logf("200 runs: elapsed=%s forge_calls=%d", elapsed, calls)
	})
}

func TestNextListTransportsNeverReadForge(t *testing.T) {
	p := people(t)
	f := p.f
	seedNextPolicyRows(f, repository, 0)
	calls := installNextForge(f, "promotion", "fast")
	server := serviceHTTPServer(t, f, apifake.NewAuth(apicontract.Caller{Actor: caller(), CredentialID: "credential"}))
	for _, tc := range []struct{ path, tool, args string }{
		{"/api/runs?limit=1", "run_list", `{"limit":1}`},
		{"/api/runs?latest=true", "run_list", `{"latest":true}`},
		{"/api/repos", "repo_list", `{}`},
		{"/api/issues", "issue_list", `{}`},
	} {
		rest := scopedHTTPRequest(server, "GET", tc.path, "")
		mcp := scopedMCPRequest(server, tc.tool, tc.args)
		if rest.Code != 200 || mcp.Code != 200 {
			t.Fatal(tc.tool, rest.Code, rest.Body.String(), mcp.Code, mcp.Body.String())
		}
		if *calls != 0 {
			t.Fatalf("%s REST/MCP made %d forge calls", tc.tool, *calls)
		}
	}
}

func TestNextSingleReadUsesOneForgeLookupAndBriefCache(t *testing.T) {
	for _, lookup := range []string{"promotion", "rerun"} {
		for _, mode := range []string{"fast", "error"} {
			t.Run(lookup+"/"+mode, func(t *testing.T) { checkNextSingleCache(t, lookup, mode) })
		}
	}
}

func checkNextSingleCache(t *testing.T, lookup, mode string) {
	t.Helper()

	f := nextForgeFixture(t, lookup)
	calls := installNextForge(f, lookup, mode)
	extra := 0
	if lookup == "promotion" {
		resolve := f.git.Resolve
		f.git.Resolve = func(ctx context.Context, repo, ref string) (gitport.Ref, error) {
			extra++
			return resolve(ctx, repo, ref)
		}
	}
	for _, reader := range []string{"run_get", "run_wait", "run_get"} {
		rows, err := nextBudgetRead(t.Context(), f, reader)
		if err != nil {
			t.Fatal(err)
		}
		requireNextBudgetAdvice(t, rows, lookup, mode)
	}
	if *calls != 1 || extra != 0 {
		t.Fatalf("three single reads: forge_calls=%d unused_ref_calls=%d", *calls, extra)
	}
	f.offset.Add(int64(6 * time.Second))
	if _, err := nextBudgetRead(t.Context(), f, "run_get"); err != nil {
		t.Fatal(err)
	}
	if *calls != 2 {
		t.Fatalf("expired advice not refreshed: calls=%d", *calls)
	}
}

func TestNextSingleConcurrentPollsShareForgeRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := nextForgeFixture(t, "promotion")
		var calls atomic.Int64
		unblock := make(chan struct{})
		f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
			calls.Add(1)
			<-unblock
			return nextPolicyReply("allow")
		}
		results := make(chan error, 8)
		for range 8 {
			go func() {
				out, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
				if err == nil && nextTestText(out.Next) != "oberth promote "+head {
					err = fmt.Errorf("advice=%q", nextTestText(out.Next))
				}
				results <- err
			}()
		}
		synctest.Wait()
		close(unblock)
		for range 8 {
			if err := <-results; err != nil {
				t.Fatal(err)
			}
		}
		if calls.Load() != 1 {
			t.Fatalf("concurrent forge reads=%d", calls.Load())
		}
	})
}

func TestNextCachedPolicyUsesCurrentCallerAuthority(t *testing.T) {
	f := nextForgeFixture(t, "promotion")
	calls := 0
	f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
		calls++
		return nextPolicyReply("denied")
	}
	got, err := f.s.RunGet(t.Context(), admin(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, got.RunSummary, "oberth promote "+head)
	got, err = f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, got.RunSummary, "oberth log "+runID)
	if calls != 1 {
		t.Fatal("policy not shared between current callers", calls)
	}
	f.store.Actors[caller().Fingerprint] = actor.Actor{Identity: caller().Identity, Fingerprint: caller().Fingerprint, AuthMethod: caller().AuthMethod, Scope: []string{"hidden"}}
	if _, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID}); err == nil {
		t.Fatal("cached advice bypassed current repository scope")
	}
}

func TestNextSingleCacheWaiterRespectsAdviceBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := nextForgeFixture(t, "promotion")
		var calls atomic.Int64
		unblock := make(chan struct{})
		f.source.File = func(ctx context.Context, _, _ string) (gitport.Ref, gitport.File, error) {
			calls.Add(1)
			select {
			case <-unblock:
				return nextPolicyReply("allow")
			case <-ctx.Done():
				return gitport.Ref{}, gitport.File{}, ctx.Err()
			}
		}
		leader := make(chan error, 1)
		go func() { _, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID}); leader <- err }()
		synctest.Wait()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := nextBudgetTime()
		got, err := f.s.RunGet(ctx, caller(), viewQuery{ID: runID})
		if err != nil || ctx.Err() != nil {
			t.Fatal(err, ctx.Err())
		}
		requireNextAdvice(t, got.RunSummary, "oberth log "+runID)
		if elapsed := nextBudgetTime().Sub(start); elapsed != 500*time.Millisecond {
			t.Fatal("waiter ignored advice budget", elapsed)
		}
		close(unblock)
		if err := <-leader; err != nil {
			t.Fatal(err)
		}
		got, err = f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
		if err != nil {
			t.Fatal(err)
		}
		requireNextAdvice(t, got.RunSummary, "oberth promote "+head)
		if calls.Load() != 1 {
			t.Fatalf("waiter started another forge read: %d", calls.Load())
		}
	})
}

func TestNextMissingLocalFactsNeverUseActionSource(t *testing.T) {
	for _, lookup := range []string{"promotion", "rerun"} {
		t.Run(lookup, func(t *testing.T) {
			f := nextForgeFixture(t, lookup)
			calls := installNextForge(f, lookup, "fast")
			f.c.AdviceFile = nil
			f.c.AdviceRef = nil
			f.restart(t)
			got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
			if err != nil {
				t.Fatal(err)
			}
			requireNextAdvice(t, got.RunSummary, "oberth log "+runID)
			if *calls != 0 {
				t.Fatalf("unknown local facts fell through to action source: calls=%d", *calls)
			}
		})
	}
}
