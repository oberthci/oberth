package service_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNextRejectedAdmissionRecovery(t *testing.T) {
	f := rejectedNextFixture(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := f.store.native.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	decision, err := f.s.Decide(t.Context(), update())
	if err != nil || decision.Action != "run" {
		t.Fatal("full-run push should remain authorized", decision, err)
	}
	t.Logf("rejected run: has admission=%t; default snapshot=%q; native UID=%q; steps=%d; full-run push action=%q; next=%q", stored.HasAdmission, stored.DefaultBranch(), stored.Origin.NativeUID(), len(got.Steps), decision.Action, nextTestText(got.Next))
	requireNextAdvice(t, got.RunSummary, "git push oberth HEAD -o oberth.run=1 # fix and commit first")
	for _, view := range readNextViews(t, f, stored) {
		requireNextAdvice(t, view, "git push oberth HEAD -o oberth.run=1 # fix and commit first")
	}
	if got.Status != stepmodel.RunFailed {
		t.Fatal(got.Status)
	}
}

func TestNextListSkipsPromotionSnapshot(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	for _, id := range []string{runID, strings.Repeat("b", 32), strings.Repeat("c", 32)} {
		r.ID = id
		f.store.native.SeedRun(r)
	}
	reads := 0
	policy := f.source.File
	f.source.File = func(ctx context.Context, repo, path string) (gitport.Ref, gitport.File, error) {
		reads++
		return policy(ctx, repo, path)
	}
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: repository, Limit: 100})
	if err != nil || len(page.Runs) != 3 {
		t.Fatal(page, err)
	}
	t.Logf("rows=%d; repositories=1; fresh default/policy reads=%d", len(page.Runs), reads)
	if reads != 0 {
		t.Fatal("run list read upstream policy", reads)
	}
	for _, row := range page.Runs {
		requireNextAdvice(t, row.RunSummary, "oberth log "+row.ID)
	}
}

func rejectedNextFixture(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	b := batch(t)
	b.Runs[0].Prepared = nil
	b.Runs[0].Rejected = &stateport.RejectedAdmission{ID: runID, Failure: stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Retry: stepmodel.RetryHint{Action: stepmodel.RetryRerun}}, Findings: []admissioncontract.Finding{{Path: "pipeline", Code: "invalid", Reason: "admission refused", Remedy: "Fix the pipeline."}}}
	if _, err := f.s.Accept(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestNextRejectedAdmissionWithoutPushUsesDetails(t *testing.T) {
	for _, kind := range []string{"default branch", "unknown key policy", "unavailable default"} {
		t.Run(kind, func(t *testing.T) {
			f := rejectedNextFixture(t)
			r, err := f.store.native.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "default branch":
				r.Ref = "refs/heads/main"
			case "unknown key policy":
				f.store.PolicyError = fixtureProblem()
			case "unavailable default":
				f.source.Default = func(context.Context, string) (string, error) { return "", fixtureProblem() }
			}
			f.store.native.SeedRun(r)
			q := update()
			q.Ref = r.Ref
			if _, err := f.s.Decide(t.Context(), q); err == nil {
				t.Fatal("fixture unexpectedly permits push")
			}
			for _, view := range readNextViews(t, f, r) {
				requireNextAdvice(t, view, "oberth run get "+runID+" --detail")
			}
		})
	}
}

func TestNextPolicySnapshotFailuresAndRequestLifetime(t *testing.T) {
	for _, kind := range []string{"denied", "invalid", "unavailable"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			seedNextPolicyRows(f, repository, 0)
			reads := 0
			mode := kind
			f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
				reads++
				return nextPolicyReply(mode)
			}
			call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
			if err != nil {
				t.Fatal(err)
			}
			requirePolicyRun(t, call, false)
			mode = "allow"
			requirePolicyRun(t, call, false)
			f.offset.Add(int64(6 * time.Second))
			requirePolicyRun(t, call, true)
			if reads != 2 {
				t.Fatalf("three requests across TTL: source reads=%d want 2", reads)
			}
		})
	}
}

func seedNextPolicyRows(f *fixture, repo string, offset int) {
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	r.Repo = repo
	for i := 0; i < 3; i++ {
		r.ID = fmt.Sprintf("%032x", offset+i+1)
		if offset == 0 && i == 0 {
			r.ID = runID
		}
		f.store.native.SeedRun(r)
	}
}

func TestNextPolicySnapshotKeepsRepositoryAndCommitScope(t *testing.T) {
	f := setup(t)
	other := "origin/team/other"
	f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "origin", Name: "other", Canonical: other})
	seedNextPolicyRows(f, repository, 0)
	seedNextPolicyRows(f, other, 10)
	// The second fixture seed recreates the original root run without bindings.
	r, err := f.store.native.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	nextSnapshot(&r)
	f.store.native.SeedRun(r)
	current := strings.Repeat("b", 40)
	r.ID = strings.Repeat("f", 32)
	r.CommitSHA = &current
	r.ObjectSHA = current
	f.store.native.SeedRun(r)
	f.store.native.SeedRepository(stateport.Repository{ID: 3, Upstream: "hidden", Name: "private", Canonical: "hidden/team/private"})
	hidden := r.Clone()
	hidden.ID = strings.Repeat("e", 32)
	hidden.Repo = "hidden/team/private"
	f.store.native.SeedRun(hidden)
	reads := map[string]int{}
	f.source.File = func(_ context.Context, repo, _ string) (gitport.Ref, gitport.File, error) {
		reads[repo]++
		content := "uplinks_may_promote: true\n"
		if repo == other {
			content = "uplinks_may_promote: false\n"
		}
		return gitport.Ref{Name: "refs/heads/main", ObjectSHA: current, CommitSHA: current}, gitport.File{Bytes: []byte(content)}, nil
	}
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Limit: 100})
	if err != nil || len(page.Runs) != 7 {
		t.Fatal(page, err)
	}
	for _, row := range page.Runs {
		want := "oberth log " + row.ID
		requireNextAdvice(t, row.RunSummary, want)
		got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: row.ID})
		if err != nil {
			t.Fatal(err)
		}
		if row.Repo == repository && *row.CommitSHA != current {
			want = "oberth promote " + *row.CommitSHA
		}
		requireNextAdvice(t, got.RunSummary, want)
	}
	if len(reads) != 2 || reads[repository] != 1 || reads[other] != 1 {
		t.Fatal("snapshot not shared per repository", reads)
	}
}

func TestNextPolicySnapshotDoesNotAuthorizePromotion(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	f.store.native.SeedRun(r)
	var captured context.Context
	allow := true
	reads := 0
	f.source.File = func(ctx context.Context, _ string, _ string) (gitport.Ref, gitport.File, error) {
		captured = ctx
		reads++
		content := "uplinks_may_promote: false\n"
		if allow {
			content = "uplinks_may_promote: true\n"
		}
		return gitport.Ref{Name: "refs/heads/main", ObjectSHA: strings.Repeat("b", 40), CommitSHA: strings.Repeat("b", 40)}, gitport.File{Bytes: []byte(content)}, nil
	}
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, got.RunSummary, "oberth promote "+head)
	allow = false
	_, err = f.s.PreparePromote(context.WithoutCancel(captured), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
	requireCode(t, err, publicerr.Forbidden)
	if reads != 2 {
		t.Fatal("explicit promotion reused an advisory snapshot", reads)
	}
}

func nextPolicyReply(mode string) (gitport.Ref, gitport.File, error) {
	if mode == "unavailable" {
		return gitport.Ref{}, gitport.File{}, errors.New("fixture upstream unavailable")
	}
	content := "uplinks_may_promote: false\n"
	switch mode {
	case "invalid":
		content = "unknown: true\n"
	case "allow":
		content = "uplinks_may_promote: true\n"
	}
	return gitport.Ref{Name: "refs/heads/main", ObjectSHA: strings.Repeat("b", 40), CommitSHA: strings.Repeat("b", 40)}, gitport.File{Bytes: []byte(content)}, nil
}

func requirePolicyRun(t *testing.T, call apicontract.Call[apicontract.RunRecord], allow bool) {
	t.Helper()
	row, err := call(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := "oberth log " + row.ID
	if allow {
		want = "oberth promote " + head
	}
	requireNextAdvice(t, row.RunSummary, want)
}

func TestNextMixedListsSkipDefaultAndPolicyAdvice(t *testing.T) {
	f := setup(t)
	seedNextPolicyRows(f, repository, 0)
	r, err := f.store.native.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status = stepmodel.RunFailed
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
	for i := 0; i < 3; i++ {
		r.ID = fmt.Sprintf("%032x", 100+i)
		f.store.native.SeedRun(r)
	}
	newest, err := f.store.native.Run(t.Context(), fmt.Sprintf("%032x", 3))
	if err != nil {
		t.Fatal(err)
	}
	newest.Sequence = 0 // Numbered again, after the failed runs.
	f.store.native.SeedRun(newest)
	files, branches := 0, 0
	file, branch := f.source.File, f.source.Default
	f.source.File = func(ctx context.Context, repo, path string) (gitport.Ref, gitport.File, error) {
		files++
		return file(ctx, repo, path)
	}
	f.source.Default = func(ctx context.Context, repo string) (string, error) { branches++; return branch(ctx, repo) }
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: repository, Limit: 100})
	if err != nil || len(page.Runs) != 6 {
		t.Fatal(page, err)
	}
	if files != 0 || branches != 0 {
		t.Fatalf("list advice read source: policy=%d default=%d want zero", files, branches)
	}
	for _, row := range page.Runs {
		want := "oberth log " + row.ID
		if row.Status == stepmodel.RunFailed {
			want = "oberth run get 00000000000000000000000000000003 # newer run"
		}
		requireNextAdvice(t, row.RunSummary, want)
	}
}

func TestNextRejectedAdmissionPolicyFileFailureKeepsPush(t *testing.T) {
	f := rejectedNextFixture(t)
	f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
		return gitport.Ref{Name: "refs/heads/main", ObjectSHA: head, CommitSHA: head}, gitport.File{}, errors.New("fixture policy file unavailable after checkout")
	}
	decision, err := f.s.Decide(t.Context(), update())
	if err != nil || decision.Action != "run" {
		t.Fatal(decision, err)
	}
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, got.RunSummary, "git push oberth HEAD -o oberth.run=1 # fix and commit first")
}

func TestNextSnapshotDoesNotAuthorizeDefaultPushOrResume(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	nextSnapshot(&r)
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
	f.store.native.SeedRun(r)
	var captured context.Context
	original := f.source.Default
	f.source.Default = func(ctx context.Context, repo string) (string, error) {
		captured = ctx
		return original(ctx, repo)
	}
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || got.Advisory != readLogsAdvice || captured == nil {
		t.Fatal(got.Advisory, err)
	}
	f.source.Default = func(context.Context, string) (string, error) { return r.Ref, nil }
	current := context.WithoutCancel(captured)
	_, err = f.s.Decide(current, update())
	requireCode(t, err, publicerr.Forbidden)
	fix := strings.Repeat("c", 40)
	f.git.Resolve = func(context.Context, string, string) (gitport.Ref, error) {
		return gitport.Ref{Name: r.Ref, ObjectSHA: fix, CommitSHA: fix}, nil
	}
	call, err := f.s.PrepareRunResume(current, workerCaller(), apicontract.RunResumeArgs{ID: r.ID, Commit: fix})
	_, err = execute(current, call, err)
	requireCode(t, err, publicerr.InvalidTransition)
}
