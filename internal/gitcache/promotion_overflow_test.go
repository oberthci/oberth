package gitcache_test

import (
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewPromotionMessageOverflowDeclinesAttribution(t *testing.T) {
	f := gittest.New(t)
	c := f.Cache(t, nil)
	f.Write(t, "repair.txt", []byte("repair\n"))
	f.Git(t, f.Work, "add", ".")
	path := filepath.Join(f.Root, "message")
	if err := os.WriteFile(path, []byte("fix: repair (#42)\n\n"+strings.Repeat("x", 4<<20)), 0600); err != nil {
		t.Fatal(err)
	}
	f.Git(t, f.Work, "commit", "-F", path)
	source := f.Git(t, f.Work, "rev-parse", "HEAD")
	f.Git(t, f.Store(), "fetch", f.Work, source)
	p, err := c.PreparePromotion(t.Context(), gitport.PromotionRequest{Repository: gittest.Repository, Source: sourcecontract.Revision{Repository: gittest.Repository, Commit: source}, Target: gitport.Ref{Name: "refs/heads/main", ObjectSHA: f.Commit, CommitSHA: f.Commit}, ActionReceipt: "review-overflow"})
	if err != nil {
		t.Fatalf("optional attribution blocked promotion: %v", err)
	}
	if len(p.Commits) != 0 || p.Result.CommitSHA == "" {
		t.Fatal("overflow must retain promotion but decline attribution")
	}
}
