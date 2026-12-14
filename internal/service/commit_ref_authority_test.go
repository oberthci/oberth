package service_test

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
)

func TestCommitRefWaitTimeoutChecksCurrentAuthority(t *testing.T) {
	for _, change := range []string{"revoke", "hide-repository"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := setup(t)
				call, err := f.s.PrepareWait(t.Context(), caller(), viewQuery{Repo: repository, Ref: "main"}, time.Second)
				if err != nil {
					t.Fatal(err)
				}
				done := make(chan waitOutcome, 1)
				go func() { out, err := call(t.Context()); done <- waitOutcome{out, err} }()
				synctest.Wait()
				f.store.mu.Lock()
				a := f.store.Actors[caller().Fingerprint]
				if change == "revoke" {
					delete(f.store.Actors, a.Fingerprint)
				} else {
					a.Scope = []string{"private"}
					f.store.Actors[a.Fingerprint] = a
				}
				f.store.mu.Unlock()
				out := <-done
				if out.err == nil || out.result.CommitSHA != "" {
					t.Fatal("timeout delivered commit after authority changed", out)
				}
			})
		})
	}
}

func TestCommitRefAbsenceChecksAuthorityAfterGit(t *testing.T) {
	f := setup(t)
	f.git.Resolve = func(_ context.Context, _ string, ref string) (gitport.Ref, error) {
		f.store.mu.Lock()
		a := f.store.Actors[caller().Fingerprint]
		a.Scope = []string{"private"}
		f.store.Actors[a.Fingerprint] = a
		f.store.mu.Unlock()
		return gitport.Ref{Name: ref, ObjectSHA: head, CommitSHA: head}, nil
	}
	_, err := f.s.Status(t.Context(), caller(), viewQuery{Repo: repository, Ref: "main"})
	if err == nil || strings.Contains(err.Error(), head) {
		t.Fatal("absence named a commit after its repository became hidden", err)
	}
}
