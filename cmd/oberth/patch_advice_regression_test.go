//go:build linux

package main

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSavedPatchRepositoryRefusalNamesExpiry(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunPassed, "")
	r, err := f.o.c.store.Run(t.Context(), f.id)
	if err != nil {
		t.Fatal(err)
	}
	until := r.FinishedAt.Add(24 * time.Hour).UTC().Format(time.RFC3339Nano)
	for _, action := range []string{"archive", "remove"} {
		t.Run(action, func(t *testing.T) {
			var err error
			if action == "archive" {
				body, e := f.o.cache.Archive(t.Context(), f.run.Repo)
				err = e
				if body != nil {
					_ = body.Close()
				}
			} else {
				err = f.o.cache.Remove(t.Context(), f.run.Repo)
			}
			assertSavedPatchRetentionMessage(t, f.id, until, err)
		})
	}
}

func assertSavedPatchRetentionMessage(t *testing.T, id, until string, err error) {
	t.Helper()
	var retained *gitcache.RetainedError
	if !errors.As(err, &retained) || retained.Owner != id {
		t.Fatal("saved patch did not refuse repository action", err)
	}
	want := "saved patch still retains source. Retry at " + until + ", after the saved patch expires. Owner: " + id
	if err.Error() != want {
		t.Fatal("refusal lost its actual reason, owner or retry time", err)
	}
	if utf8.RuneCountInString(retained.Reason()) > 40 || utf8.RuneCountInString(retained.Remedy()) > 120 || strings.ContainsAny(retained.Remedy(), "\r\n") {
		t.Fatal("refusal is not a whole bounded line", err)
	}
}

func TestSavedPatchGoneSourceDoesNotStopRepositoryCollection(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunPassed, "")
	f.git.Git(t, f.storePath, "gc", "--prune=now")
	// An unrelated unowned commit in the same repository must still be collected.
	tree := f.git.Git(t, f.storePath, "hash-object", "-t", "tree", "-w", "/dev/null")
	orphan := f.git.Git(t, f.storePath, "-c", "user.name=Oberth", "-c", "user.email=ci@oberth.ci", "commit-tree", tree, "-m", "orphan source")
	svc := f.service(t, true)
	if err := f.o.cache.GC(t.Context()); err != nil {
		t.Fatal("gone saved-patch source blocked collection", err)
	}
	if _, err := f.o.cache.SourceTree(t.Context(), sourcecontract.Revision{Repository: f.run.Repo, Commit: orphan}); err == nil {
		t.Fatal("unowned source survived collection")
	}
	// Source failure remains available from the explicit patch read.
	read, err := svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: f.id})
	if err != nil {
		t.Fatal(err)
	}
	_, err = read(t.Context())
	if err == nil || publicerr.Classify(err).Reason() != stateport.AssistPatchSourceGone {
		t.Fatal("gone patch not explained", err)
	}
}
