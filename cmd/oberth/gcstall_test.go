//go:build linux

package main

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestGCStallEndedLostSourcePreservesOtherSavedPatch(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		t.Run(string(status), func(t *testing.T) {
			f := newPatchKeepFixture(t, stepmodel.RunPassed, "")
			lost := addLostPatchOwner(t, f, string(status))
			svc := f.service(t, true)
			for range 2 {
				if err := f.o.cache.GC(t.Context()); err != nil {
					t.Fatal("ended lost source stalled repository", err)
				}
				assertGCStallPatchRead(t, svc, f.id, "")
				assertGCStallPatchRead(t, svc, lost, stateport.AssistPatchSourceGone)
			}
			refs := f.git.Git(t, f.storePath, "for-each-ref", "--format=%(refname)", "refs/oberth/keep/")
			if strings.Contains(refs, "/orphan/") || !strings.Contains(refs, "/"+f.id+"/"+f.git.Commit) {
				t.Fatal("collection failed to release orphan or restore surviving owner", refs)
			}
			assertGCStallRepositoryBlocked(t, f)
			f.timer.Step(24 * time.Hour)
			assertGCStallOwnersReleased(t, f, lost)
		})
	}
}

func TestGCStallActiveLostSourceStillStopsCleanup(t *testing.T) {
	for _, mode := range []string{"active", "held"} {
		t.Run(mode, func(t *testing.T) {
			f := newPatchKeepFixture(t, stepmodel.RunPassed, "")
			lost := addLostPatchOwner(t, f, mode)
			svc := f.service(t, true)
			assertGCStallPatchRead(t, svc, f.id, "")
			for range 2 {
				assertGCStallLiveRefusal(t, f)
				f.timer.Step(24 * time.Hour)
			}
			// Age alone cannot turn a live owner's missing source into an omission.
			if err := svc.Finished(t.Context(), service.FinishedRun{RunID: lost, Status: stepmodel.RunFailed}); err != nil {
				t.Fatal(err)
			}
			if err := f.o.cache.GC(t.Context()); err != nil {
				t.Fatal("durably ended owner still stalled cleanup", err)
			}
			f.timer.Step(24 * time.Hour)
			assertGCStallOwnersReleased(t, f, lost)
		})
	}
}

// Both owners use real admission, checkpoint and terminal producers in one store.
func addLostPatchOwner(t *testing.T, f *patchKeepFixture, mode string) string {
	t.Helper()
	r, err := f.o.c.store.Run(t.Context(), f.id)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.o.cache.Keep(t.Context(), r.ID, r.Admission.SourceBindings); err != nil {
		t.Fatal(err)
	}
	tree := f.git.Git(t, f.storePath, "rev-parse", f.git.Commit+"^{tree}")
	lost := f.git.Git(t, f.storePath, "-c", "user.name=Oberth", "-c", "user.email=ci@oberth.ci", "commit-tree", tree, "-m", "lost patch source")
	config, w := prepareHoldWorkflow(t, f.deliveryFixture, io.Discard, holdWorkflowFixture{
		runID: "1234567890abcdef1234567890abcdef", commit: lost, document: patchChannelWorkflow,
	})
	configurePatchChannels(t, &config, w, f.timer.Now)
	config.PatchStore = f.config.PatchStore
	id := sealEndedServicePatch(t, f.deliveryFixture, config, w)
	svc := endedPatchService(t, f.deliveryFixture, newTestExecutor(t, config))
	if mode == "held" {
		f.recordGCStallHold(t, svc, newTestExecutor(t, config), id)
	} else if mode != "active" {
		if err := svc.Finished(t.Context(), service.FinishedRun{RunID: id, Status: stepmodel.RunStatus(mode)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.git.Git(t, f.storePath, "gc", "--prune=now")
	_, err = f.o.cache.SourceTree(t.Context(), sourcecontract.Revision{Repository: f.run.Repo, Commit: lost})
	var absent *gitport.AbsentError
	if !errors.As(err, &absent) {
		t.Fatal("fixture did not actually lose the commit", err)
	}
	// Require the collector to re-pin the surviving owner before deleting this ref.
	f.git.Git(t, f.storePath, "update-ref", "-d", "refs/oberth/keep/"+f.id+"/"+f.git.Commit)
	if err := f.o.cache.Keep(t.Context(), "orphan", r.Admission.SourceBindings); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *patchKeepFixture) recordGCStallHold(t *testing.T, svc *service.Service, native *argojob.Executor, id string) {
	t.Helper()
	run, err := f.o.c.store.Run(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	holds, err := native.Holds(t.Context(), recordedRunBinding(run))
	if err != nil || len(holds) != 1 {
		t.Fatal("fixture did not observe a held run", holds, err)
	}
	if err := svc.Held(t.Context(), holds[0].HeldNotice); err != nil {
		t.Fatal(err)
	}
}

func assertGCStallPatchRead(t *testing.T, svc *service.Service, id, reason string) {
	t.Helper()
	read, err := svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	patch, err := read(t.Context())
	if reason != "" {
		if err == nil || publicerr.Classify(err).Reason() != reason || patch.Available || patch.Patch != "" {
			t.Fatal("lost source patch read changed", patch, err)
		}
	} else if err != nil || !patch.Available || !strings.Contains(patch.Patch, "+"+patchChannelCanary) {
		t.Fatal("surviving saved patch unreadable", patch, err)
	}
}

func assertGCStallLiveRefusal(t *testing.T, f *patchKeepFixture) {
	t.Helper()
	for _, operation := range []func() error{
		func() error { return f.o.cache.GC(t.Context()) },
		func() error { return f.o.cache.Remove(t.Context(), f.run.Repo) },
		func() error {
			body, err := f.o.cache.Archive(t.Context(), f.run.Repo)
			if body != nil {
				_ = body.Close()
			}
			return err
		},
	} {
		var refused *gitcache.RefusalError
		if err := operation(); !errors.As(err, &refused) || refused.Field != "recorded source" {
			t.Fatal("active missing source did not stop operation", err)
		}
	}
	refs := f.git.Git(t, f.storePath, "for-each-ref", "--format=%(refname)", "refs/oberth/keep/")
	if !strings.Contains(refs, "/orphan/") {
		t.Fatal("stalled collection deleted refs", refs)
	}
}

func assertGCStallRepositoryBlocked(t *testing.T, f *patchKeepFixture) {
	t.Helper()
	body, err := f.o.cache.Archive(t.Context(), f.run.Repo)
	if body != nil {
		_ = body.Close()
	}
	assertSavedPatchRetainedError(t, f.id, err)
	assertSavedPatchRetainedError(t, f.id, f.o.cache.Remove(t.Context(), f.run.Repo))
}

func assertGCStallOwnersReleased(t *testing.T, f *patchKeepFixture, lost string) {
	t.Helper()
	page, err := f.o.liveOwners(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, owner := range page.Owners {
		if owner.ID == f.id || owner.ID == lost {
			t.Fatal("expired ended owner still retained", owner.ID)
		}
	}
	f.assertSourceReleased(t)
	body, err := f.o.cache.Archive(t.Context(), f.run.Repo)
	if err != nil {
		t.Fatal("released owners blocked archive", err)
	}
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.o.cache.Remove(t.Context(), f.run.Repo); err != nil {
		t.Fatal("released owners blocked removal", err)
	}
}
