package gitcache_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
)

// Registration changes cannot supply another branch, address or catalogue's proof.
// Ancestry uses the registration receipt; imports also recheck identity.
func TestEvidenceRechecksEveryRegistrationField(t *testing.T) {
	for _, phase := range []string{"snapshot", "ancestry"} {
		for _, field := range []string{"address", "catalogue", "branch"} {
			t.Run(phase+"/"+field, func(t *testing.T) {
				checkRegistrationField(t, phase, field)
			})
		}
	}
}

func TestCompatibleImportNeverRenewsEitherProofTime(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	snapshotAt := advanceEvidence(x, gitcache.RefreshInterval)
	barrier := stopEvidence(t, x.c, "snapshot")
	done := make(chan error, 1)
	go func() { done <- x.c.Fetch(t.Context(), pinnedPipeline) }()
	barrier.wait(t)
	headAt := advanceEvidence(x, time.Second)
	pinCurrent(t, x)
	advanceEvidence(x, gitcache.CacheTrustWindow+time.Nanosecond)
	barrier.open()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	gotHead, gotSnapshot, _, _ := gitcache.EvidenceTimes(x.c, pinnedPipeline)
	if !gotHead.Equal(headAt) || !gotSnapshot.Equal(snapshotAt) {
		t.Fatal("import invented freshness", gotHead, gotSnapshot)
	}
	x.forge.arm(t, "pipeline")
	gitcache.SetHeadWait(x.c, 100*time.Millisecond)
	if got := <-asyncPin(t, x, x.pipeline.Commit); got.reachable || got.err == nil {
		t.Fatal("expired carried proof authorized a pin", got)
	}
}

func TestLocalInventoryNeverRenewsSnapshotObservation(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	observed := advanceEvidence(x, 0)
	barrier := stopEvidence(t, x.c, "snapshot inventory")
	done := make(chan error, 1)
	go func() { done <- x.c.Fetch(t.Context(), pinnedPipeline) }()
	barrier.wait(t)
	advanceEvidence(x, gitcache.CacheTrustWindow+time.Nanosecond)
	barrier.open()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	_, at, _, _ := gitcache.EvidenceTimes(x.c, pinnedPipeline)
	if !at.Equal(observed) {
		t.Fatal("local inventory renewed snapshot observation", at, observed)
	}
	if err := x.c.Close(); err != nil {
		t.Fatal(err)
	}
	x.c = reviewNew(t, x.cfg)
	gitcache.SetRefreshWait(x.c, time.Second)
	x.forge.arm(t, "pipeline")
	gitcache.SetHeadWait(x.c, 100*time.Millisecond)
	if got := <-asyncPin(t, x, x.pipeline.Commit); got.reachable || got.err == nil {
		t.Fatal("local inventory granted fresh proof after restart", got)
	}
}

func TestInterruptedImportSuppliesNoProofAfterRestart(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	x.pipeline.Git(t, x.pipeline.Work, "push", x.pipeline.Bare, "HEAD:refs/heads/nightly")
	barrier := stopEvidence(t, x.c, "snapshot publication")
	done := make(chan error, 1)
	go func() { done <- x.c.Fetch(t.Context(), pinnedPipeline) }()
	barrier.wait(t)
	store := filepath.Join(x.f.Root, "cache", "origin", "team", "pipeline.git")
	stamp := filepath.Join(store, "oberth-refreshed")
	if err := os.Remove(stamp); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Mkdir(stamp, 0700); err != nil {
		t.Fatal(err)
	}
	barrier.open()
	if err := <-done; err == nil {
		t.Fatal("failed stamp publication reported success")
	}
	if err := x.c.Close(); err != nil {
		t.Fatal(err)
	}
	x.c = reviewNew(t, x.cfg)
	x.forge.arm(t, "pipeline")
	gitcache.SetHeadWait(x.c, 100*time.Millisecond)
	if got := <-asyncPin(t, x, x.pipeline.Commit); got.reachable || got.err == nil {
		t.Fatal("incomplete import supplied proof after restart", got)
	}
}

func TestUnfinishedEvidenceMarkerFencesAValidStamp(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	store := filepath.Join(x.f.Root, "cache", "origin", "team", "pipeline.git")
	if err := os.WriteFile(filepath.Join(store, "oberth-reconcile"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := x.c.Close(); err != nil {
		t.Fatal(err)
	}
	x.c = reviewNew(t, x.cfg)
	gitcache.SetRefreshWait(x.c, time.Second)
	gitcache.SetHeadWait(x.c, 100*time.Millisecond)
	if got := <-asyncPin(t, x, x.pipeline.Commit); got.reachable || got.err == nil {
		t.Fatal("unfinished evidence publication supplied a trusted snapshot", got)
	}
}

func TestUnchangedSnapshotKeepsItsReconciliationMarker(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	barrier := stopEvidence(t, x.c, "snapshot publication")
	done := make(chan error, 1)
	go func() { done <- x.c.Fetch(t.Context(), pinnedPipeline) }()
	barrier.wait(t)
	store := filepath.Join(x.f.Root, "cache", "origin", "team", "pipeline.git")
	marker, err := os.ReadFile(filepath.Join(store, "oberth-reconcile"))
	if err != nil || len(strings.Fields(string(marker))) != 0 {
		t.Fatal("unchanged snapshot omitted its reconciliation marker", string(marker), err)
	}
	barrier.open()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestHeadObservationHasItsOwnInclusiveTrustWindow(t *testing.T) {
	for _, age := range []time.Duration{-time.Nanosecond, gitcache.CacheTrustWindow - time.Nanosecond, gitcache.CacheTrustWindow, gitcache.CacheTrustWindow + time.Nanosecond} {
		t.Run(age.String(), func(t *testing.T) {
			x := newPinFixture(t)
			x.start(t)
			x.forge.arm(t, "none")
			advanceEvidence(x, gitcache.CacheTrustWindow+time.Second)
			pinCurrent(t, x)
			advanceEvidence(x, age)
			x.forge.arm(t, "pipeline")
			gitcache.SetHeadWait(x.c, 100*time.Millisecond)
			got := <-asyncPin(t, x, x.pipeline.Commit)
			want := age >= 0 && age <= gitcache.CacheTrustWindow
			if got.reachable != want || (got.err == nil) != want {
				t.Fatal("head proof escaped its own age bound", age, got)
			}
		})
	}
}

func TestFreshSnapshotStillDecidesAfterCompatibleHeadExpires(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	pinCurrent(t, x)
	advanceEvidence(x, 5*time.Minute)
	if err := x.c.Fetch(t.Context(), pinnedPipeline); err != nil {
		t.Fatal(err)
	}
	advanceEvidence(x, 10*time.Minute+time.Nanosecond)
	x.forge.arm(t, "pipeline")
	gitcache.SetHeadWait(x.c, 100*time.Millisecond)
	if got := <-asyncPin(t, x, x.pipeline.Commit); !got.reachable || got.err != nil {
		t.Fatal("an expired compatible head hid a fresh snapshot", got)
	}
}

func TestFirstSlowPinConsumesAnIndependentlyDemandedSnapshot(t *testing.T) {
	x := newPinFixture(t)
	var refreshes, objects atomic.Int64
	x.cfg.Observe = func(s sourcedelivery.Summary) {
		if s.Phase == sourcedelivery.Refresh {
			refreshes.Add(int64(s.Leaders))
		}
		if s.Phase == sourcedelivery.Object {
			objects.Add(int64(s.Leaders))
		}
	}
	x.start(t)
	gitcache.WaitBackground(x.c)
	refreshes.Store(0)
	objects.Store(0)
	advanceEvidence(x, gitcache.CacheTrustWindow)
	x.forge.arm(t, "pipeline")
	x.forge.holdOnly(t, "refs/heads/main^{}")
	done := asyncPin(t, x, x.pipeline.Commit)
	reviewWait(t, x.forge.log)
	if err := x.c.Fetch(t.Context(), pinnedPipeline); err != nil {
		t.Fatal(err)
	}
	if got := <-done; got.err != nil || !got.reachable {
		t.Fatal("first caller missed independently completed evidence", got)
	}
	if refreshes.Load() != 1 || objects.Load() != 0 {
		t.Fatal("pin launched additional work", refreshes.Load(), objects.Load())
	}
}

func TestSlowPinNeverWaitsForAnUncommittedSnapshot(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	gitcache.SetHeadWait(x.c, time.Duration(1<<63-1))
	gitcache.SetRefreshWait(x.c, time.Duration(1<<63-1))
	advanceEvidence(x, gitcache.CacheTrustWindow)
	x.forge.arm(t, "none")
	expireHead := gitcache.HoldSlowHead(t, x.c, pinnedPipeline)
	barrier := stopEvidence(t, x.c, "snapshot publication")
	done := asyncPin(t, x, x.pipeline.Commit)
	waitHeadPin(t, x, done)
	refreshed := make(chan error, 1)
	go func() { refreshed <- x.c.Fetch(t.Context(), pinnedPipeline) }()
	barrier.wait(t)
	select {
	case got := <-done:
		t.Fatal("caller left before the import barrier", got)
	default:
	}
	// An unanswered forge makes the pin choose from completed evidence
	// while the caller is still live and snapshot publication is paused.
	expireHead()
	select {
	case got := <-done:
		var refusal interface{ Reason() string }
		if got.reachable || !errors.As(got.err, &refusal) || refusal.Reason() != gitcache.ReasonForgeSilent {
			t.Fatal("pin did not refuse the unanswered forge before snapshot publication", got)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("pin did not decide while snapshot publication was blocked")
	}
	barrier.open()
	if err := <-refreshed; err != nil {
		t.Fatal(err)
	}
}

func TestPinSelectsCompletedEvidenceWhenMaterializationIsSuperseded(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	f := x.pipeline
	f.Write(t, "next", []byte("a newly answered head"))
	a := f.CommitFile(t, "next")
	f.Git(t, f.Work, "push", f.Bare, a+":refs/heads/main")
	barrier := stopEvidence(t, x.c, "head object")
	done := asyncPin(t, x, a)
	barrier.wait(t)
	f.Write(t, "later", []byte("a later head reaching the pin"))
	b := f.CommitFile(t, "later")
	f.Git(t, f.Work, "push", f.Bare, b+":refs/heads/main")
	if err := x.c.Fetch(t.Context(), pinnedPipeline); err != nil {
		t.Fatal(err)
	}
	barrier.open()
	if got := <-done; !got.reachable || got.err != nil {
		t.Fatal("materialization lost an already completed current proof", got)
	}
}

func TestResidentPinNeedsNoTrackingRead(t *testing.T) {
	x := newPinFixture(t)
	x.cfg.Binary = reviewWrapper(t, x.f)
	x.start(t)
	log := filepath.Join(x.f.Root, "commands.jsonl")
	before, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	pinCurrent(t, x)
	after, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after[len(before):]), "refs/oberth/upstream/") {
		t.Fatal("healthy pin reread an already committed tracking head")
	}
}

func TestTopicPublicationCannotReviveAnOlderDefault(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	a := rewriteProducer(t, x)
	store := filepath.Join(x.f.Root, "cache", "origin", "team", "pipeline.git")
	x.f.Git(t, store, "fetch", x.pipeline.Work, a)
	if got := <-asyncPin(t, x, a); !got.reachable || got.err != nil {
		t.Fatal(got)
	}
	publishEvidenceTopic(t, x, a)
	x.forge.arm(t, "pipeline")
	x.forge.holdOnly(t, "refs/heads/main^{}")
	gitcache.SetHeadWait(x.c, 100*time.Millisecond)
	if got := <-asyncPin(t, x, x.pipeline.Commit); got.reachable {
		t.Fatal("topic publication revived an older default proof", got)
	}
}

func publishEvidenceTopic(t *testing.T, x *pinFixture, commit string) {
	t.Helper()
	store := filepath.Join(x.f.Root, "cache", "origin", "team", "pipeline.git")
	x.f.Git(t, store, "update-ref", "refs/heads/published", commit)
	absent := ""
	r := model.Publication{ID: "topic-evidence", Actor: "actor", Repo: pinnedPipeline, Ref: "refs/heads/published", ObjectSHA: commit, CommitSHA: &commit, PreviousSHA: &absent, ReceivedHeads: []string{""}}
	if _, err := x.c.Publish(t.Context(), r); err != nil {
		t.Fatal(err)
	}
}

func TestLivePolicyNeverBorrowsAPublicationSnapshot(t *testing.T) {
	for _, kind := range []string{"topic", "default"} {
		t.Run(kind, func(t *testing.T) {
			x := newPinFixture(t)
			x.start(t)
			advanceEvidence(x, -gitcache.RefreshInterval)
			x.forge.arm(t, "none")
			barrier := stopEvidence(t, x.c, "head object")
			done := make(chan pinResult, 1)
			go func() {
				_, reachable, err := x.c.DefaultAncestor(t.Context(), sourcecontract.Revision{Repository: pinnedPipeline, Commit: x.pipeline.Commit})
				done <- pinResult{reachable: reachable, err: err}
			}()
			barrier.wait(t)
			// A constant clock leaves only ordering to distinguish the proof.
			if kind == "default" {
				publishUnchanged(t, x)
			} else {
				publishEvidenceTopic(t, x, x.pipeline.Commit)
			}
			barrier.open()
			if got := <-done; got.reachable || got.err == nil {
				t.Fatal("live policy borrowed a publication snapshot", got)
			}
		})
	}
}

func TestPublicationCacheRejectsAChangedRegistration(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	barrier := stopEvidence(t, x.c, "publication")
	done := make(chan struct{})
	// The fixture prepares the accepted local topic before publishing it.
	var published error
	store := filepath.Join(x.f.Root, "cache", "origin", "team", "pipeline.git")
	commit, absent := x.pipeline.Commit, ""
	x.f.Git(t, store, "update-ref", "refs/heads/published", commit)
	r := model.Publication{ID: "changed-registration", Actor: "actor", Repo: pinnedPipeline, Ref: "refs/heads/published", ObjectSHA: commit, CommitSHA: &commit, PreviousSHA: &absent, ReceivedHeads: []string{""}}
	go func() { _, published = x.c.Publish(t.Context(), r); close(done) }()
	barrier.wait(t)
	if err := x.c.RegistrationChange(t.Context(), pinnedPipeline, func() error { x.move(pinnedPipeline, x.moved); return nil }); err != nil {
		t.Fatal(err)
	}
	barrier.open()
	<-done
	if published == nil {
		t.Fatal("publication imported after upstream registration changed")
	}
	if _, err := os.Stat(filepath.Join(store, "refs", "oberth", "upstream", "heads", "published")); !os.IsNotExist(err) {
		t.Fatal("old publication moved new-registration tracking", err)
	}
	if got := x.f.Git(t, store, "rev-parse", "refs/heads/published"); got != commit {
		t.Fatal("accepted local topic was changed", got)
	}
}

func TestIncompleteIdentityDoesNotSuppressDemandRefresh(t *testing.T) {
	x := newPinFixture(t)
	var refreshes atomic.Int64
	x.cfg.Observe = func(s sourcedelivery.Summary) {
		if s.Phase == sourcedelivery.Refresh {
			refreshes.Add(int64(s.Leaders))
		}
	}
	x.start(t)
	gitcache.WaitBackground(x.c)
	refreshes.Store(0)
	r, err := x.cfg.Upstream(t.Context(), pinnedPipeline)
	if err != nil {
		t.Fatal(err)
	}
	stamp := filepath.Join(x.f.Root, "cache", "origin", "team", "pipeline.git", "oberth-refreshed")
	identityWithoutBranch := fmt.Sprintf("%s\x00%d", r.URL, r.RepositoryID)
	data := x.cfg.Now().Format(time.RFC3339Nano) + "\n" + identityWithoutBranch
	if err := os.WriteFile(stamp, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	x.forge.arm(t, "pipeline")
	x.forge.holdOnly(t, "refs/heads/main^{}")
	gitcache.SetHeadWait(x.c, 100*time.Millisecond)
	if got := <-asyncPin(t, x, x.pipeline.Commit); got.reachable || got.err == nil {
		t.Fatal("incomplete identity authorized a pin", got)
	}
	x.forge.release()
	gitcache.WaitBackground(x.c)
	if refreshes.Load() != 1 {
		t.Fatal("unbound stamp suppressed demanded refresh", refreshes.Load())
	}
}

func TestCallerDeadlineRemainsThePinCause(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "pipeline")
	x.forge.holdOnly(t, "refs/heads/main^{}")
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	done := make(chan error, 1)
	go func() {
		_, _, err := x.c.Pin(ctx, sourcecontract.Revision{Repository: pinnedPipeline, Commit: x.pipeline.Commit})
		done <- err
	}()
	reviewWait(t, x.forge.log)
	cancel(context.DeadlineExceeded)
	if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("pin replaced the caller deadline cause", err)
	}
}

func checkRegistrationField(t *testing.T, phase, field string) {
	t.Helper()

	x := newPinFixture(t)
	original := x.cfg.Upstream
	var mu sync.Mutex
	changed := false
	x.cfg.Upstream = func(ctx context.Context, repo string) (gitcache.Remote, error) {
		r, err := original(ctx, repo)
		mu.Lock()
		defer mu.Unlock()
		if changed && repo == pinnedPipeline {
			switch field {
			case "address":
				r.URL = x.moved.Bare
			case "catalogue":
				r.RepositoryID++
			case "branch":
				r.DefaultBranch = "refs/heads/other"
			}
		}
		return r, err
	}
	x.start(t)
	x.forge.arm(t, "none")
	barrier := stopEvidence(t, x.c, phase)
	done := make(chan error, 1)
	if phase == "snapshot" {
		go func() { done <- x.c.Fetch(t.Context(), pinnedPipeline) }()
	} else {
		go func() { got := <-asyncPin(t, x, x.pipeline.Commit); done <- got.err }()
	}
	barrier.wait(t)
	change := func() error { mu.Lock(); changed = true; mu.Unlock(); return nil }
	if phase == "ancestry" {
		if err := x.c.RegistrationChange(t.Context(), pinnedPipeline, change); err != nil {
			t.Fatal(err)
		}
	} else {
		_ = change()
	}
	barrier.open()
	if err := <-done; err == nil {
		t.Fatal("changed registration supplied proof")
	}
}
