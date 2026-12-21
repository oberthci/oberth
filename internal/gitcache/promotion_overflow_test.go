package gitcache_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestReviewPromotionMessageOverflowDeclinesAttribution(t *testing.T) {
	f := gittest.New(t)
	var declines atomic.Int32
	c := f.CacheWithDiagnostics(t, func(reason, _ string) {
		if reason == "commit range exceeds 4 MiB" {
			declines.Add(1)
		}
	}, nil)
	source := commitWithOversizedMessage(t, f)
	p, mentions, err := c.PreparePromotionWithIssues(t.Context(), gitport.PromotionRequest{
		Repository:    gittest.Repository,
		Source:        sourcecontract.Revision{Repository: gittest.Repository, Commit: source},
		Target:        gitport.Ref{Name: "refs/heads/main", ObjectSHA: f.Commit, CommitSHA: f.Commit},
		ActionReceipt: "review-overflow",
	})
	if err != nil {
		t.Fatalf("optional attribution blocked promotion: %v", err)
	}
	if len(mentions) != 0 || len(p.Commits) != 0 || len(p.RevertedCommits) != 0 || p.Result.CommitSHA == "" {
		t.Fatalf("overflow must retain promotion but decline attribution, mentions %v", mentions)
	}
	if got := declines.Load(); got != 1 {
		t.Fatalf("overflow reported %d times, want one", got)
	}
	if _, err = c.Publish(t.Context(), promotionPublication(f, p)); err != nil {
		t.Fatal(err)
	}
	if got := f.Git(t, f.Bare, "rev-parse", "refs/heads/main"); got != p.Result.CommitSHA {
		t.Fatalf("promoted ref = %s, want %s", got, p.Result.CommitSHA)
	}
}

func TestReceiveMessageOverflowDeclinesAttribution(t *testing.T) {
	t.Run("push", func(t *testing.T) { checkReceiveMessageOverflow(t, false) })
	t.Run("restart replay", func(t *testing.T) { checkReceiveMessageOverflow(t, true) })
}

func checkReceiveMessageOverflow(t *testing.T, restart bool) {
	t.Helper()
	f := gittest.New(t)
	cfg := reviewConfig(t, f)
	cfg.PreReceive = func(context.Context, gitcache.ReceiveEvent, *gitcache.ReceiveSource) error { return nil }
	c := reviewNew(t, cfg)
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	f.Git(t, f.Store(), "fetch", f.Bare, "refs/heads/main:refs/heads/main")
	source := commitWithOversizedMessage(t, f)
	// Receive only the ref update. The commit is already in the local store.
	refOnly := *f
	refOnly.Commit = source
	attempts := 0
	r := gitcache.ReceiveRequest{
		Repository: gittest.Repository, Actor: "agent", Fingerprint: "key", AlwaysRun: true,
		Admission: gitcache.ReleaseAdmission{DefaultBranch: "refs/heads/main", SHA: f.Commit},
		Input:     existingCommitInput(t, &refOnly, "empty", ""),
		Output:    io.Discard,
		Deliver: func(ctx context.Context, event gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
			attempts++
			assertReceiveOverflowHasNoMentions(t, ctx, event, source)
			if restart && attempts == 1 {
				return gitcache.ReceiveFeedback{}, io.ErrUnexpectedEOF
			}
			return gitcache.ReceiveFeedback{}, nil
		},
	}
	err := c.Receive(t.Context(), r)
	wantAttempts := 1
	if restart {
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("receive did not leave accepted delivery pending: %v", err)
		}
		if err = c.Close(); err != nil {
			t.Fatal(err)
		}
		c = reviewNew(t, cfg)
		err = c.ReplayPending(t.Context(), r.Deliver)
		wantAttempts++
	}
	if err != nil || attempts != wantAttempts || completionState(t, f) != "absent" {
		t.Fatalf("receive did not finish: %v, %d deliveries", err, attempts)
	}
	if got := f.Git(t, f.Store(), "rev-parse", "refs/heads/topic"); got != source {
		t.Fatalf("received ref = %s, want %s", got, source)
	}
}

func assertReceiveOverflowHasNoMentions(t *testing.T, ctx context.Context, event gitcache.ReceiveEvent, source string) {
	t.Helper()
	lookup := model.ReceiveIssueLookup(ctx)
	if lookup == nil {
		t.Error("receive has no issue lookup")
		return
	}
	request := model.CIRequest{ReceiveID: event.ID, Repo: event.Repository, Ref: "refs/heads/topic", ObjectSHA: source, CommitSHA: &source}
	if got := lookup(ctx, request); len(got) != 0 {
		t.Errorf("oversized range attributed issues %v", got)
	}
}

func commitWithOversizedMessage(t *testing.T, f *gittest.Fixture) string {
	t.Helper()
	f.Git(t, f.Work, "commit", "--allow-empty", "-m", "Earlier repair (#41)")
	f.Write(t, "repair.txt", []byte("repair\n"))
	f.Git(t, f.Work, "add", ".")
	path := filepath.Join(f.Root, "message")
	if err := os.WriteFile(path, []byte("fix: repair (#42)\n\n"+strings.Repeat("x", 4<<20)), 0600); err != nil {
		t.Fatal(err)
	}
	f.Git(t, f.Work, "commit", "-F", path)
	f.Git(t, f.Work, "commit", "--allow-empty", "-m", "Follow-up repair (#43)")
	source := f.Git(t, f.Work, "rev-parse", "HEAD")
	f.Git(t, f.Store(), "fetch", f.Work, source)
	return source
}
