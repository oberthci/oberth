//go:build linux

package gitcache_test

import (
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestDefaultProofRevalidatesEvidenceAfterAncestry(t *testing.T) {
	for _, entry := range []string{"default", "received"} {
		for _, change := range []string{"compatible head", "registration receipt"} {
			t.Run(entry+"/"+change, func(t *testing.T) {
				checkDefaultProofFence(t, entry, change)
			})
		}
	}
}

func checkDefaultProofFence(t *testing.T, entry, change string) {
	t.Helper()
	c, repo, read := proofFenceRead(t, entry)
	barrier := stopEvidence(t, c, "ancestry")
	done := make(chan pinResult, 1)
	go func() {
		reachable, err := read()
		done <- pinResult{reachable: reachable, err: err}
	}()
	barrier.wait(t)
	if change == "compatible head" {
		if err := c.DefaultHead(t.Context(), repo); err != nil {
			t.Fatal(err)
		}
	} else if err := c.RegistrationChange(t.Context(), repo, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	barrier.open()
	got := <-done
	if change == "compatible head" {
		if got.err != nil || !got.reachable {
			t.Fatal("compatible observation defeated the live proof", got)
		}
	} else {
		if got.err == nil || got.reachable {
			t.Fatal("proof authorized across a registration receipt", got)
		}
		var refusal *publicerr.Error
		if !errors.As(got.err, &refusal) || refusal.Reason() != gitcache.ReasonEvidenceChanged {
			t.Fatal("proof supersession has wrong public reason", got.err)
		}
	}
}

func proofFenceRead(t *testing.T, entry string) (*gitcache.Cache, string, func() (bool, error)) {
	t.Helper()
	if entry == "received" {
		c, at, id, _ := receivedProofWaitFixture(t)
		return c, at.Repository, func() (bool, error) {
			_, reachable, err := c.ReceivedDefaultAncestor(t.Context(), at, id)
			return reachable, err
		}
	}
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	at := sourcecontract.Revision{Repository: pinnedPipeline, Commit: x.pipeline.Commit}
	return x.c, at.Repository, func() (bool, error) {
		_, reachable, err := x.c.DefaultAncestor(t.Context(), at)
		return reachable, err
	}
}
