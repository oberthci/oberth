package gitcache_test

import (
	"bytes"
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/testwait"
)

// packagedWrapper pauses the fixture's own Git: an older system Git does not
// announce a ref transaction before it locks the refs.
func packagedWrapper(t *testing.T, f *gittest.Fixture) string {
	t.Helper()
	script := reviewWrapper(t, f)
	body, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	system := []byte("os.execv('/usr/bin/git'")
	if bytes.Count(body, system) != 1 {
		t.Fatal("Git wrapper changed")
	}
	if err = testwait.WriteExecutable(script, bytes.Replace(body, system, []byte("os.execv('"+f.Binary+"'"), 1), 0700); err != nil {
		t.Fatal(err)
	}
	return script
}

// A second push right after the first meets the first one's background
// delivery to the forge. It waits; the delivery still records its ref.
func TestQuickSecondPushPassesAfterTheFirstIsPublished(t *testing.T) {
	f := gittest.New(t)
	f.RequirePreparingPhase(t)
	cfg := reviewConfig(t, f)
	cfg.Binary = packagedWrapper(t, f)
	cfg.PreReceive = func(context.Context, gitcache.ReceiveEvent, *gitcache.ReceiveSource) error { return nil }
	c := thirdInit(t, cfg)
	f.Git(t, f.Store(), "update-ref", "refs/heads/topic", f.Commit)
	f.Write(t, "next.txt", []byte("next\n"))
	next := f.CommitFile(t, "next")
	finish := sync.OnceFunc(pauseReferencePublication(t, c, f))
	defer finish()
	waits := 0
	gitcache.OnPublicationWait(c, func() { waits++; finish() })
	delivered := receiveWithReferenceHook(t, c, f, referencePush{test: referencePreparationCase{name: "quick", input: "change"}, next: next})
	if waits != 1 || delivered != 1 {
		t.Fatal("second push did not wait once and pass", waits, delivered)
	}
	if got := f.Git(t, f.Store(), "rev-parse", "refs/heads/topic"); got != next {
		t.Fatal("second push lost its ref", got)
	}
	if got := f.Git(t, f.Bare, "rev-parse", "refs/heads/topic"); got != f.Commit {
		t.Fatal("first push was not published before the second", got)
	}
}

type waitingPushes struct {
	fixture *gittest.Fixture
	cache   *gitcache.Cache
	end     func()
	waiting chan struct{}
}

// heldPublication keeps a publication of refs/heads/topic open.
func heldPublication(t *testing.T) *waitingPushes {
	t.Helper()
	f := gittest.New(t)
	f.RequirePreparingPhase(t)
	c := receiveCache(t, f, func(context.Context, gitcache.ReceiveEvent, *gitcache.ReceiveSource) error { return nil })
	// Only another receive or the end of the publication may end a wait here.
	gitcache.SetPublicationWait(c, time.Hour)
	p := &waitingPushes{fixture: f, cache: c, waiting: make(chan struct{}, 8)}
	p.end = sync.OnceFunc(gitcache.HoldReceivePublication(c, gittest.Repository, "refs/heads/topic"))
	t.Cleanup(p.end)
	gitcache.OnPublicationWait(c, func() { p.waiting <- struct{}{} })
	return p
}

type startedPush struct {
	request  gitcache.ReceiveRequest
	feedback *waitingReceive
	done     chan error
}

func (p *waitingPushes) push(t *testing.T, branch, actor string) *startedPush {
	t.Helper()
	s := &startedPush{request: newBranchRequest(t, p.fixture, branch), feedback: &waitingReceive{ready: make(chan struct{})}, done: make(chan error, 1)}
	s.request.Actor, s.request.Fingerprint, s.request.Diagnostics = actor, actor+"-key", s.feedback
	go func() { s.done <- p.cache.Receive(t.Context(), s.request) }()
	return s
}

func requireBusyRefusal(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "another push is in progress. Try again after the other push finishes.") {
		t.Fatal("waiting push did not give way with its refusal", err)
	}
}

func (p *waitingPushes) requireRefs(t *testing.T, want string) {
	t.Helper()
	if got := strings.Join(strings.Fields(p.fixture.Git(t, p.fixture.Store(), "for-each-ref", "--format=%(refname:short)", "refs/heads")), " "); got != want {
		t.Fatalf("pushed branches are %q, want %q", got, want)
	}
}

// The waiting push holds the repository's receive slot, so it gives way.
func TestWaitingPublicationDoesNotBlockOtherBranch(t *testing.T) {
	p := heldPublication(t)
	first := p.push(t, "topic", "agent")
	<-p.waiting
	other := p.push(t, "other", "other-agent")
	requireBusyRefusal(t, <-first.done)
	if err := <-other.done; err != nil {
		t.Fatal("unrelated branch was refused", err)
	}
	p.requireRefs(t, "main other")
	p.end()
	if err := <-p.push(t, "topic", "agent").done; err != nil {
		t.Fatal("push after the publication was refused", err)
	}
	p.requireRefs(t, "main other topic")
}

// A receive that queued before the wait began gets the slot as well.
func TestQueuedPushEndsALaterPublicationWait(t *testing.T) {
	p := heldPublication(t)
	release, err := p.cache.BeginReceive(t.Context(), gitcache.ReceiveRequest{Repository: gittest.Repository})
	if err != nil {
		t.Fatal(err)
	}
	// Both pushes queue behind this receive; either may get the slot first.
	first, other := p.push(t, "topic", "agent"), p.push(t, "other", "other-agent")
	<-first.feedback.ready
	<-other.feedback.ready
	release()
	if err := <-other.done; err != nil {
		t.Fatal("unrelated branch was refused", err)
	}
	p.end()
	if err := <-first.done; err != nil {
		requireBusyRefusal(t, err)
	}
}

// Two pushes of one ref and a third of another: none waits behind a waiter,
// and the last of the ref may still wait for the publication.
func TestThirdPushPassesWaitingPushes(t *testing.T) {
	p := heldPublication(t)
	first := p.push(t, "topic", "agent")
	<-p.waiting
	second := p.push(t, "topic", "second-agent")
	requireBusyRefusal(t, <-first.done)
	<-p.waiting
	third := p.push(t, "other", "other-agent")
	requireBusyRefusal(t, <-second.done)
	if err := <-third.done; err != nil {
		t.Fatal("third push was refused", err)
	}
	last := p.push(t, "topic", "agent")
	<-p.waiting
	p.end()
	if err := <-last.done; err != nil {
		t.Fatal("single waiting push was refused", err)
	}
	p.requireRefs(t, "main other topic")
}
