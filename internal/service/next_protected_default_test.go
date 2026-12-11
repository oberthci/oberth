package service_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestNextConfiguredProtectionDiffersFromUpstreamDefault(t *testing.T) {
	f := rejectedNextFixture(t)
	r, err := f.store.native.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Ref = "refs/heads/main"
	f.store.native.SeedRun(r)
	f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
		return gitport.Ref{Name: "refs/heads/upstream-default", ObjectSHA: head, CommitSHA: head}, gitport.File{Bytes: []byte("uplinks_may_promote: true\n")}, nil
	}
	q := update()
	q.Ref = r.Ref
	_, err = f.s.Decide(t.Context(), q)
	requireCode(t, err, publicerr.Forbidden)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	requireNextAdvice(t, got.RunSummary, "oberth run get "+runID+" --detail")
}

func TestNextPushOnlyPageAvoidsUpstreamPolicyRead(t *testing.T) {
	f := rejectedNextFixture(t)
	r, err := f.store.native.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 3; i++ {
		r.ID = fmt.Sprintf("%032x", i)
		f.store.native.SeedRun(r)
	}
	branches, files := 0, 0
	f.source.Default = func(context.Context, string) (string, error) { branches++; return "refs/heads/main", nil }
	f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
		files++
		return gitport.Ref{}, gitport.File{}, fmt.Errorf("unused upstream policy")
	}
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: repository, Limit: 100})
	if err != nil || len(page.Runs) != 3 {
		t.Fatal(page, err)
	}
	for _, row := range page.Runs {
		requireNextAdvice(t, row.RunSummary, "git push oberth HEAD -o oberth.run=1 # fix and commit first")
	}
	if branches != 1 || files != 0 {
		t.Fatal("push-only page fetched upstream policy or repeated configuration", branches, files)
	}
}
