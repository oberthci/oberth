package gitcache_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestRefusedPushWithOpenInputReleasesRepository(t *testing.T) {
	for _, shape := range []string{"deletions", "pack", "mixed"} {
		t.Run(shape, func(t *testing.T) { checkRefusedOpenPush(t, shape) })
	}
}

func checkRefusedOpenPush(t *testing.T, shape string) {
	t.Helper()
	f := gittest.New(t)
	f.RequirePreparingPhase(t)
	c := receiveCache(t, f, func(context.Context, gitcache.ReceiveEvent, *gitcache.ReceiveSource) error { return nil })
	for _, name := range []string{"topic", "second", "third"} {
		f.Git(t, f.Store(), "update-ref", "refs/heads/"+name, f.Commit)
	}
	f.Write(t, "next.txt", []byte("new source\n"))
	next := f.CommitFile(t, "next")
	updates := []gitcache.RefUpdate{{Ref: "refs/heads/topic", OldSHA: f.Commit}}
	switch shape {
	case "deletions":
		updates = append(updates, gitcache.RefUpdate{Ref: "refs/heads/second", OldSHA: f.Commit}, gitcache.RefUpdate{Ref: "refs/heads/third", OldSHA: f.Commit})
	case "pack":
		updates[0].NewSHA = next
	case "mixed":
		updates = append(updates, gitcache.RefUpdate{Ref: "refs/heads/second", OldSHA: f.Commit, NewSHA: next})
	}
	end := gitcache.HoldReceivePublication(c, gittest.Repository, "refs/heads/topic")
	defer end()
	gitcache.SetPublicationWait(c, 20*time.Millisecond)
	waits := 0
	gitcache.OnPublicationWait(c, func() { waits++ })
	before := publicReceiveRefs(t, f)
	request := openPushRequest(t, f, updates)
	var feedback bytes.Buffer
	request.Diagnostics = &feedback
	request.Deliver = func(context.Context, gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
		t.Error("refused push reached delivery")
		return gitcache.ReceiveFeedback{}, nil
	}
	copies := inputForwarders(t)
	err := receiveOpenPushOverSSH(t, c, request)
	want := "another push is in progress. Try again after the other push finishes."
	reason, remedy, _ := strings.Cut(want, ". ")
	if !strings.Contains(feedback.String(), want) || len(reason) > 80 || len(remedy) > 120 || waits == 0 {
		t.Fatal("busy publication did not return its whole refusal", err, feedback.String(), waits)
	}
	if publicReceiveRefs(t, f) != before || completionState(t, f) != "absent" {
		t.Fatal("refused push retained refs or receive state")
	}
	other := openPushRequest(t, f, []gitcache.RefUpdate{{Ref: "refs/heads/other", NewSHA: next}})
	if err := receiveOpenPush(t, c, other); err != nil {
		t.Fatal("refused push retained the repository slot", err)
	}
	_ = other.Input.Close()
	_ = request.Input.Close()
	requireInputForwarders(t, copies)
}

func openPushRequest(t *testing.T, f *gittest.Fixture, updates []gitcache.RefUpdate) gitcache.ReceiveRequest {
	t.Helper()
	data := receiveBatchInput(t, f, updates, nil)
	tail, peer := io.Pipe()
	input := &openPushInput{Reader: io.MultiReader(data, tail), data: data, tail: tail}
	t.Cleanup(func() { _ = input.Close(); _ = peer.Close(); _ = data.Close() })
	return gitcache.ReceiveRequest{
		Repository: gittest.Repository, Actor: "agent", Fingerprint: "key",
		Admission: gitcache.ReleaseAdmission{DefaultBranch: "refs/heads/main", SHA: f.Commit},
		Input:     input, Output: io.Discard,
		Deliver: func(context.Context, gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
			return gitcache.ReceiveFeedback{}, nil
		},
	}
}

type openPushInput struct {
	io.Reader
	data io.ReadCloser
	tail *io.PipeReader
}

func (r *openPushInput) Close() error { return r.tail.Close() }

func receiveOpenPush(t *testing.T, c *gitcache.Cache, request gitcache.ReceiveRequest) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err := c.Receive(ctx, request)
	if ctx.Err() != nil {
		t.Fatal("receive waited for client EOF after native Git exited", err)
	}
	return err
}

func inputForwarders(t *testing.T) int {
	t.Helper()
	var stacks bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&stacks, 2); err != nil {
		t.Fatal(err)
	}
	return strings.Count(stacks.String(), "gitcache.forwardInput.func1(")
}

func requireInputForwarders(t *testing.T, before int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		after := inputForwarders(t)
		if after <= before {
			t.Logf("input forwarding goroutines: before=%d after=%d", before, after)
			return
		}
		if ctx.Err() != nil {
			t.Fatalf("input forwarding goroutines leaked: before=%d after=%d", before, after)
		}
		runtime.Gosched()
	}
}

func TestOpenPushPreservesLargeSlowAndInterruptedPacks(t *testing.T) {
	for _, mode := range []string{"normal", "large", "slow", "interrupted"} {
		t.Run(mode, func(t *testing.T) { checkOpenPack(t, mode) })
	}
}

func checkOpenPack(t *testing.T, mode string) {
	t.Helper()
	f := gittest.New(t)
	c := receiveCache(t, f, func(context.Context, gitcache.ReceiveEvent, *gitcache.ReceiveSource) error { return nil })
	body := []byte("whole source\n")
	if mode == "large" || mode == "slow" || mode == "interrupted" {
		body = make([]byte, 4<<20)
		if _, err := rand.Read(body); err != nil {
			t.Fatal(err)
		}
	}
	f.Write(t, "source.bin", body)
	next := f.CommitFile(t, "pack")
	request := openPushRequest(t, f, []gitcache.RefUpdate{{Ref: "refs/heads/topic", NewSHA: next}})
	var status bytes.Buffer
	request.Output = &status
	deliveries := 0
	request.Deliver = func(context.Context, gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
		deliveries++
		return gitcache.ReceiveFeedback{}, nil
	}
	copies := inputForwarders(t)
	if mode == "slow" || mode == "interrupted" {
		stageOpenPack(t, c, &request, mode == "interrupted")
	} else if err := receiveOpenPush(t, c, request); err != nil {
		t.Fatal("complete open pack refused", err)
	}
	_ = request.Input.Close()
	requireInputForwarders(t, copies)
	if mode == "interrupted" {
		requireInterruptedPack(t, f, status.String(), deliveries)
	} else {
		if deliveries != 1 {
			t.Fatal("complete pack lost its status or delivery", deliveries, status.String())
		}
		requireCompletePack(t, f, next, status.String())
	}
	if completionState(t, f) != "absent" {
		t.Fatal("pack retained receive state")
	}
}

func requireInterruptedPack(t *testing.T, f *gittest.Fixture, status string, deliveries int) {
	t.Helper()
	if deliveries != 0 || !strings.Contains(status, "unpack ") || strings.Contains(status, "unpack ok") || strings.Contains(status, "ok refs/heads/topic") {
		t.Fatal("interrupted pack reported success or reached delivery", deliveries, status)
	}
	if got := f.Git(t, f.Store(), "for-each-ref", "--format=%(refname)", "refs/heads/topic"); got != "" {
		t.Fatal("interrupted pack applied a partial ref", got)
	}
}

func requireCompletePack(t *testing.T, f *gittest.Fixture, next, status string) {
	t.Helper()
	if !strings.Contains(status, "ok refs/heads/topic") {
		t.Fatal("complete pack lost its status", status)
	}
	if got := f.Git(t, f.Store(), "rev-parse", "refs/heads/topic"); got != next {
		t.Fatal("open pack lost its reference", got)
	}
	if got := f.Git(t, f.Store(), "rev-parse", next+":source.bin"); got != f.Git(t, f.Work, "rev-parse", next+":source.bin") {
		t.Fatal("received pack lost source content", got)
	}
	f.Git(t, f.Store(), "fsck", "--strict", "--no-dangling")
}

func stageOpenPack(t *testing.T, c *gitcache.Cache, request *gitcache.ReceiveRequest, interrupt bool) {
	t.Helper()
	input := request.Input.(*openPushInput)
	data, err := io.ReadAll(input.data)
	if err != nil {
		t.Fatal(err)
	}
	_ = input.Close()
	reader, peer := io.Pipe()
	request.Input = reader
	release, stalled, written := make(chan struct{}), make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { _ = reader.Close(); _ = peer.Close() })
	go func() {
		defer close(written)
		_, _ = peer.Write(data[:len(data)/2])
		close(stalled)
		<-release
		if interrupt {
			_ = peer.CloseWithError(io.ErrUnexpectedEOF)
			return
		}
		_, _ = peer.Write(data[len(data)/2:])
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Receive(ctx, *request) }()
	select {
	case <-stalled:
	case <-ctx.Done():
		close(release)
		<-written
		<-done
		t.Fatal("native receive did not consume the first half")
	}
	select {
	case err := <-done:
		close(release)
		<-written
		t.Fatal("receive finished with a partial pack", err)
	default:
	}
	close(release)
	err = <-done
	<-written
	if ctx.Err() != nil || (err != nil && !interrupt) {
		t.Fatal("slow or interrupted pack outcome changed", interrupt, err)
	}
}
