//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
)

func TestLogStoragePreviewBoundCacheProductLinks(t *testing.T) {
	a, root := statePreviewWithShim(t)
	binary, err := exec.LookPath("git")
	storageUsageOK(t, err)
	cache, err := gitcache.New(t.Context(), gitcache.Config{Root: filepath.Join(root, "git"), Scratch: filepath.Join(root, "scratch"), Binary: binary, HookBinary: a.owner.platform.executable})
	storageUsageOK(t, err)
	t.Cleanup(func() { storageUsageOK(t, cache.Close()) })
	for i := range 10 {
		repo := fmt.Sprintf("origin/team/widget-%d", i)
		storageUsageOK(t, cache.Init(t.Context(), repo))
		// An empty receive installs the product hooks without changing refs.
		storageUsageOK(t, cache.Receive(t.Context(), gitcache.ReceiveRequest{
			Repository: repo, Actor: "operator", Fingerprint: "key",
			Admission: gitcache.ReleaseAdmission{DefaultBranch: "refs/heads/main"},
			Input:     io.NopCloser(strings.NewReader("0000")), Output: io.Discard, Diagnostics: io.Discard,
		}))
		for _, hook := range []string{"pre-receive", "reference-transaction"} {
			target, err := os.Readlink(filepath.Join(root, "git", repo+".git", "hooks", hook))
			if err != nil || target != a.owner.platform.executable {
				t.Fatal("cache did not create its hook", hook, target, err)
			}
		}
	}
	preview, err := a.logStoragePreview(t.Context())
	storageUsageOK(t, err)
	checkCompleteState(t, preview.State)
}
