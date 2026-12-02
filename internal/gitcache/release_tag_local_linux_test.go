package gitcache_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
)

func TestLocalReleaseTagDelivery(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"lightweight", "annotated"} {
		for _, forge := range []string{"absent", "identical", "conflict"} {
			t.Run(kind+"/"+forge, func(t *testing.T) { checkLocalReleaseTagDelivery(t, kind, forge) })
		}
	}
}

func checkLocalReleaseTagDelivery(t *testing.T, kind, forge string) {
	t.Helper()
	f := gittest.New(t)
	c := f.Cache(t, nil)
	f.Write(t, "release", []byte("release source\n"))
	commit := f.CommitFile(t, "release")
	const tag = "refs/tags/v1.2.3-r1"
	args := []string{"tag", "v1.2.3-r1", commit}
	if kind == "annotated" {
		args = []string{"tag", "-a", "v1.2.3-r1", "-m", "packaging revision", commit}
	}
	f.Git(t, f.Work, args...)
	object := f.Git(t, f.Work, "rev-parse", tag)
	f.Git(t, f.Store(), "fetch", "--no-tags", f.Work, tag+":"+tag)
	want := object
	switch forge {
	case "identical":
		f.Git(t, f.Work, "push", f.Bare, tag)
	case "conflict":
		want = f.Commit
		f.Git(t, f.Bare, "update-ref", tag, want)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	unlock, err := c.BeginReceive(ctx, gitcache.ReceiveRequest{Repository: gittest.Repository})
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	r := publicationFor(f, tag, object, "")
	r.CommitSHA = &commit
	err = c.DeliverReleaseTag(ctx, r)
	var conflict *gitport.AlreadyExistsError
	if forge == "conflict" && !errors.As(err, &conflict) || forge != "conflict" && err != nil {
		t.Fatal("local release tag delivery failed", err)
	}
	if got := f.Git(t, f.Bare, "rev-parse", tag); got != want {
		t.Fatal("delivery changed the exact forge tag", got, want)
	}
	if forge != "conflict" && f.Git(t, f.Bare, "rev-parse", tag+"^{commit}") != commit {
		t.Fatal("delivered tag has another commit")
	}
}
