package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type sharedLogReaders struct {
	mu sync.Mutex
	f  *runningTailFixture
}

func (s *sharedLogReaders) follower(t *testing.T, identity string) (application, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	b := fake.Bindings()
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			q.ReaderIdentity = identity
			return s.f.reader.Read(ctx, s.f.run, q)
		}, nil
	})
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: s.f.run.ID, Status: s.f.run.Status, Steps: []stepmodel.RunStep{s.f.step()}}}, nil
	}}
	return fixture(t, b)
}

type logFollowerOutcome struct {
	id, code           int
	output, diagnostic string
}

func TestElevenLogFollowersKeepPositionAcross45SecondServerGap(t *testing.T) {
	f, pods := newShortLogFixture(t, false, 0)
	f.pods.endFollow = false
	synctest.Test(t, func(t *testing.T) {
		defer f.reader.owner.sources.closeRun("")
		readers := &sharedLogReaders{f: f}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		before, after := make(chan int, 11), make(chan int, 11)
		releaseBefore, releaseAfter := make(chan struct{}), make(chan struct{})
		openBefore, openAfter := sync.OnceFunc(func() { close(releaseBefore) }), sync.OnceFunc(func() { close(releaseAfter) })
		defer openBefore()
		defer openAfter()
		done := make(chan logFollowerOutcome, 11)
		group := &logFollowerGroup{ctx: ctx, before: before, after: after, releaseBefore: releaseBefore, releaseAfter: releaseAfter, done: done}
		group.start(t, readers)
		awaitLogFollowers(t, before, done)
		readers.mu.Lock()
		f.reader.owner.sources.closeRun(f.run.ID)
		pods.failures = 33
		readers.mu.Unlock()
		<-time.After(45 * time.Second)
		readers.mu.Lock()
		f.pods.text += "after the gap\n"
		readers.mu.Unlock()
		openBefore()
		awaitLogFollowers(t, after, done)
		readers.mu.Lock()
		f.run.Status = stepmodel.RunPassed
		f.setStatus(ctx, t, stepmodel.StepPassed)
		readers.mu.Unlock()
		openAfter()
		for range 11 {
			assertLogFollowerOutcome(t, <-done)
		}
		if pods.cuts != 33 {
			t.Fatal("short replay failures were not exercised", pods.cuts)
		}
	})
}

func waitFollowerBarrier(ctx context.Context, release <-chan struct{}) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-release:
		return nil
	}
}

func awaitLogFollowers(t *testing.T, ready <-chan int, done <-chan logFollowerOutcome) {
	t.Helper()
	for range 11 {
		select {
		case <-ready:
		case result := <-done:
			t.Fatalf("follower %d ended before the barrier: code=%d output=%q diagnostic=%q", result.id, result.code, result.output, result.diagnostic)
		}
	}
}

type logFollowerGroup struct {
	ctx                         context.Context
	before, after               chan int
	releaseBefore, releaseAfter chan struct{}
	done                        chan logFollowerOutcome
}

func (g *logFollowerGroup) start(t *testing.T, readers *sharedLogReaders) {
	t.Helper()
	for i := range 11 {
		app, out, diagnostic := readers.follower(t, fmt.Sprintf("reader-%02d", i))
		initial := true
		app.config.Wait = func(ctx context.Context, _ time.Duration) error {
			if initial {
				if strings.Count(out.String(), "first live line\n") != 1 {
					return fmt.Errorf("follower %d waited before printing its first line", i)
				}
				initial = false
				g.before <- i
				return waitFollowerBarrier(ctx, g.releaseBefore)
			}
			if strings.Contains(out.String(), "after the gap\n") {
				g.after <- i
				return waitFollowerBarrier(ctx, g.releaseAfter)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
				return nil
			}
		}
		go func() {
			code := app.run(g.ctx, []string{"log", readers.f.run.ID, "build", "--tail", "--follow"})
			g.done <- logFollowerOutcome{i, code, out.String(), diagnostic.String()}
		}()
	}
}

func assertLogFollowerOutcome(t *testing.T, result logFollowerOutcome) {
	t.Helper()
	if result.code != 0 || result.diagnostic != "" || strings.Count(result.output, "first live line\n") != 1 || strings.Count(result.output, "after the gap\n") != 1 {
		t.Errorf("follower %d lost or repeated output: code=%d output=%q diagnostic=%q", result.id, result.code, result.output, result.diagnostic)
	}
	if strings.Contains(result.output, "output starts again") {
		t.Errorf("same source reset follower %d", result.id)
	}
}
