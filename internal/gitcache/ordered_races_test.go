package gitcache_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func asyncPin(t *testing.T, x *pinFixture, commit string) <-chan pinResult {
	t.Helper()
	done := make(chan pinResult, 1)
	go func() {
		id, reachable, err := x.c.Pin(t.Context(), sourcecontract.Revision{Repository: pinnedPipeline, Commit: commit})
		done <- pinResult{id: id, reachable: reachable, err: err}
	}()
	return done
}

func capturedHead(t *testing.T, s *silentForge) {
	t.Helper()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	deadline := time.After(2 * time.Second)
	for {
		files, err := filepath.Glob(s.late + ".*.out")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if info, err := os.Stat(name); err == nil && info.Size() > 0 {
				return
			}
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("live head read did not capture its answer")
		}
	}
}

func rewriteProducer(t *testing.T, x *pinFixture) string {
	t.Helper()
	f := x.pipeline
	f.Git(t, f.Work, "checkout", "-q", "--orphan", "rewritten")
	f.Write(t, "rewrite", []byte("independent history"))
	b := f.CommitFile(t, "rewrite")
	f.Git(t, f.Work, "push", "-q", "--force", f.Bare, b+":refs/heads/main")
	return b
}

func TestLiveHeadResultCannotOutliveANewerSnapshot(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "pipeline")
	x.forge.holdOnly(t, "refs/heads/main^{}")
	x.forge.deliverLate(t)
	done := asyncPin(t, x, x.pipeline.Commit)
	capturedHead(t, x.forge)
	rewriteProducer(t, x)
	if err := x.c.Fetch(t.Context(), pinnedPipeline); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		t.Fatal("first caller left before the newer snapshot committed", got)
	default:
	}
	x.forge.releaseOne()
	got := <-done
	if got.reachable {
		t.Fatal("obsolete direct A authorized the first live caller", got)
	}
}

func TestInterveningUnchangedHeadRejectsConflictingSnapshot(t *testing.T) {
	for _, kind := range []string{"descendant", "absent"} {
		t.Run(kind, func(t *testing.T) {
			checkConflictingSnapshot(t, kind)
		})
	}
}

func readEvidenceStamp(t *testing.T, store string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(store, "oberth-refreshed"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func publishUnchanged(t *testing.T, x *pinFixture) {
	t.Helper()
	a := x.pipeline.Commit
	r := model.Publication{ID: "same-default", Actor: "actor", Repo: pinnedPipeline, Ref: "refs/heads/main", ObjectSHA: a, CommitSHA: &a, PreviousSHA: &a, ReadBack: true}
	if _, err := x.c.Publish(t.Context(), r); err != nil {
		t.Fatal(err)
	}
}

func registrationABA(t *testing.T, x *pinFixture) {
	t.Helper()
	if err := x.c.RegistrationChange(t.Context(), pinnedPipeline, func() error { x.move(pinnedPipeline, x.moved); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := x.c.RegistrationChange(t.Context(), pinnedPipeline, func() error { x.move(pinnedPipeline, x.pipeline); return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestNewEvidenceDefeatsInFlightSnapshot(t *testing.T) {
	for _, kind := range []string{"head", "absence", "refusal", "head ABA", "refusal ABA", "registration ABA", "same-default publication"} {
		t.Run(kind, func(t *testing.T) {
			checkNewEvidence(t, kind)
		})
	}
}

func TestPinRevalidatesAfterAncestry(t *testing.T) {
	for _, kind := range []string{"compatible head", "registration ABA", "same-default publication"} {
		t.Run(kind, func(t *testing.T) {
			x := newPinFixture(t)
			x.start(t)
			x.forge.arm(t, "none")
			barrier := stopEvidence(t, x.c, "ancestry")
			done := asyncPin(t, x, x.pipeline.Commit)
			barrier.wait(t)
			switch kind {
			case "compatible head":
				pinCurrent(t, x)
			case "registration ABA":
				registrationABA(t, x)
			case "same-default publication":
				publishUnchanged(t, x)
			}
			barrier.open()
			got := <-done
			if kind == "compatible head" {
				if got.err != nil || !got.reachable {
					t.Fatal("serial alone invalidated compatible ancestry", got)
				}
			} else if got.reachable || got.err == nil {
				t.Fatal("generation changed during ancestry without refusal", got)
			}
		})
	}
}

func checkConflictingSnapshot(t *testing.T, kind string) {
	t.Helper()

	x := newPinFixture(t)
	notices := &refNotices{}
	x.cfg.RefChanged = notices.record
	x.start(t)
	x.forge.arm(t, "none")
	f := x.pipeline
	f.Git(t, f.Work, "push", f.Bare, "HEAD:refs/heads/nightly")
	if kind == "absent" {
		f.Git(t, f.Bare, "update-ref", "-d", "refs/heads/main")
	} else {
		f.Write(t, "new", []byte("descendant is still incompatible"))
		b := f.CommitFile(t, "descendant")
		f.Git(t, f.Work, "push", f.Bare, b+":refs/heads/main")
	}
	barrier := stopEvidence(t, x.c, "snapshot")
	store := filepath.Join(x.f.Root, "cache", "origin", "team", "pipeline.git")
	stamp := readEvidenceStamp(t, store)
	done := make(chan error, 1)
	go func() { done <- x.c.Fetch(t.Context(), pinnedPipeline) }()
	barrier.wait(t)
	_, _, g, h := gitcache.EvidenceTimes(x.c, pinnedPipeline)
	f.Git(t, f.Bare, "update-ref", "refs/heads/main", f.Commit)
	pinCurrent(t, x)
	_, _, nextG, nextH := gitcache.EvidenceTimes(x.c, pinnedPipeline)
	if g != nextG || h == nextH {
		t.Fatal("fixture did not exercise unchanged-g/changed-h", g, nextG, h, nextH)
	}
	barrier.open()
	if err := <-done; err == nil {
		t.Fatal("conflicting snapshot committed after a compatible read")
	}
	if got := x.f.Git(t, store, "rev-parse", "refs/oberth/upstream/heads/main"); got != f.Commit {
		t.Fatal("conflicting tracking ref moved", got)
	}
	if _, err := x.c.ResolveRef(t.Context(), pinnedPipeline, "refs/heads/nightly"); err == nil {
		t.Fatal("discarded snapshot moved public refs")
	}
	if !bytes.Equal(stamp, readEvidenceStamp(t, store)) {
		t.Fatal("discarded snapshot renewed trust")
	}
	notices.mu.Lock()
	defer notices.mu.Unlock()
	if len(notices.refs) != 0 {
		t.Fatal("discarded snapshot announced changes", notices.refs)
	}
}

func checkNewEvidence(t *testing.T, kind string) {
	t.Helper()

	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	x.pipeline.Git(t, x.pipeline.Work, "push", x.pipeline.Bare, "HEAD:refs/heads/nightly")
	barrier := stopEvidence(t, x.c, "snapshot")
	done := make(chan error, 1)
	go func() { done <- x.c.Fetch(t.Context(), pinnedPipeline) }()
	barrier.wait(t)
	commitNewEvidence(t, x, kind)
	barrier.open()
	if err := <-done; err == nil {
		t.Fatal("old snapshot crossed an incompatible barrier", kind)
	}
	if _, err := x.c.ResolveRef(t.Context(), pinnedPipeline, "refs/heads/nightly"); err == nil {
		t.Fatal("old snapshot imported inventory", kind)
	}
}

func commitNewEvidence(t *testing.T, x *pinFixture, kind string) {
	t.Helper()
	switch kind {
	case "head", "head ABA":
		b := rewriteProducer(t, x)
		store := filepath.Join(x.f.Root, "cache", "origin", "team", "pipeline.git")
		x.f.Git(t, store, "fetch", x.pipeline.Work, b)
		_, _, _ = x.c.Pin(t.Context(), sourcecontract.Revision{Repository: pinnedPipeline, Commit: b})
		if kind == "head ABA" {
			x.pipeline.Git(t, x.pipeline.Bare, "update-ref", "refs/heads/main", x.pipeline.Commit)
			pinCurrent(t, x)
		}
	case "absence":
		x.pipeline.Git(t, x.pipeline.Bare, "update-ref", "-d", "refs/heads/main")
		if _, reachable, err := x.c.Pin(t.Context(), sourcecontract.Revision{Repository: pinnedPipeline, Commit: x.pipeline.Commit}); reachable || err == nil {
			t.Fatal("absence was not authoritative", reachable, err)
		}
	case "refusal", "refusal ABA":
		x.forge.arm(t, "pipeline")
		x.forge.failWith(t, gitssh.ReasonIdentityRefused)
		if got := <-asyncPin(t, x, x.pipeline.Commit); got.reachable || got.err == nil {
			t.Fatal("refusal did not fence tracking", got)
		}
		if kind == "refusal ABA" {
			x.forge.arm(t, "none")
			pinCurrent(t, x)
		}
	case "registration ABA":
		registrationABA(t, x)
	case "same-default publication":
		publishUnchanged(t, x)
	}
}
