package gitcache_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestGenerationChangeDoesNotInventAForgeTimeout(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	barrier := stopEvidence(t, x.c, "ancestry")
	done := asyncPin(t, x, x.pipeline.Commit)
	barrier.wait(t)
	publishUnchanged(t, x)
	barrier.open()
	got := <-done
	var refusal *publicerr.Error
	if got.reachable || !errors.As(got.err, &refusal) || refusal.Reason() != "source evidence changed" {
		t.Fatal("superseded live proof needs an evidence-change refusal", got)
	}
}

func TestCallerCancellationAfterAncestryKeepsItsCause(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	barrier := stopEvidence(t, x.c, "ancestry")
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	cause := errors.New("caller ended the pin")
	done := make(chan error, 1)
	go func() {
		_, _, err := x.c.Pin(ctx, sourcecontract.Revision{Repository: pinnedPipeline, Commit: x.pipeline.Commit})
		done <- err
	}()
	barrier.wait(t)
	cancel(cause)
	barrier.open()
	if err := <-done; !errors.Is(err, cause) {
		t.Fatal("final comparison lost the caller cause", err)
	}
}

func TestCacheShutdownAfterAncestryKeepsItsCause(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	barrier := stopEvidence(t, x.c, "ancestry")
	done := asyncPin(t, x, x.pipeline.Commit)
	barrier.wait(t)
	if err := x.c.Close(); err != nil {
		t.Fatal(err)
	}
	barrier.open()
	if got := <-done; got.reachable || !errors.Is(got.err, context.Canceled) {
		t.Fatal("final comparison lost the cache shutdown cause", got)
	}
}
