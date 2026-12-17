package gitcache_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
)

func TestPromotionCacheFailureNamesNativeOperation(t *testing.T) {
	t.Parallel()
	f := gittest.New(t)
	c := f.Cache(t, nil)
	// An unusable ref namespace makes the real Git update-ref fail before
	// the service can record a prepared promotion. Reads still work.
	if err := os.WriteFile(filepath.Join(f.Store(), "refs", "oberth", "keep"), []byte("blocked namespace\n"), 0600); err != nil {
		t.Fatal(err)
	}
	head, err := c.ResolveRef(t.Context(), gittest.Repository, "refs/heads/main")
	if err != nil {
		t.Fatal("cache reads failed before promotion", err)
	}
	_, err = c.PreparePromotion(t.Context(), gitport.PromotionRequest{Repository: gittest.Repository, Source: gitport.Revision{Repository: gittest.Repository, Commit: f.Commit}, Target: head, ActionReceipt: "fixture-action"})
	var outage *gitport.UnavailableError
	if !errors.As(err, &outage) || outage.Op != "git" || !strings.Contains(err.Error(), "Command: \"update-ref\".") || !strings.Contains(err.Error(), "non-directory in the way") {
		t.Fatal("native cache failure lost command or cause", err)
	}
}
