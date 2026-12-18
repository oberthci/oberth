package gitcache

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/testwait"
	"golang.org/x/crypto/ssh"
	"k8s.io/utils/clock"
)

// Native Git invokes the real shim implementation in this test process. A
// pin file without a key fails before any network connection is attempted.
func TestPromotionShimProcess(t *testing.T) {
	root := os.Getenv(gitssh.ConfigEnvironment)
	if root == "" {
		return
	}
	at := slices.Index(os.Args, "--")
	cfg, err := gitssh.Parse(os.Args[at+1:])
	if err == nil {
		cfg.Identity, cfg.KnownHosts, cfg.Scratch, cfg.Now = filepath.Join(root, "key"), filepath.Join(root, "pins"), root, (clock.RealClock{}).Now
		err = gitssh.Run(t.Context(), cfg, gitssh.IO{Input: os.Stdin, Output: io.Discard, Diagnostics: os.Stderr})
	}
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, publicerr.Classify(err))
		os.Exit(1)
	}
	os.Exit(0)
}

func promotionShim(t *testing.T) (string, string, string, *os.File) {
	t.Helper()
	root := t.TempDir()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "key"), pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pins"), []byte("# no pinned keys\n"), 0600); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(root, "git-ssh")
	body := "#!/bin/sh\nexec '" + strings.ReplaceAll(binary, "'", "'\\''") + "' -test.run=^TestPromotionShimProcess$ -- \"$@\"\n"
	if err := testwait.WriteExecutable(shim, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	return root, shim, git, lock
}

func TestShimFailureNamesCauseInPromotionAndForgeLogs(t *testing.T) {
	root, shim, git, lock := promotionShim(t)
	for _, owned := range []bool{false, true} {
		t.Run(fmt.Sprint(owned), func(t *testing.T) {
			var logs []string
			c := &Cache{rootLock: lock, config: Config{Root: root, Binary: git, Log: func(reason, detail string) { logs = append(logs, reason+": "+detail) }}}
			remote := Remote{URL: "ssh://git@forge.example/team/widget", SSHBinary: shim, SSHConfig: root, repository: "origin/team/widget"}
			if owned {
				owner := gitport.PromotionFailure{Repository: remote.repository, Source: strings.Repeat("a", 40), Stage: "policy read"}
				owner.Report = func(err *gitport.UnavailableError) { logs = append(logs, owner.Diagnostic(err).Error()) }
				remote.promotionFailure = &owner
			}
			request := command{args: []string{"ls-remote", "--", remote.URL, "refs/heads/main"}, remote: &remote}
			_, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			progress := watchProgress(cancel, 0)
			defer progress.close()
			native, detail := c.nativeCommand(request, progress, cancel)
			// The server process owner is Linux-only; the production command and
			// diagnostic boundary can also be exercised on macOS.
			nativeErr := native.Run()
			if nativeErr == nil {
				t.Fatal("shim without a pin succeeded")
			}
			err := c.commandFailure(request, detail, nativeErr)
			if err == nil || len(logs) != 1 {
				t.Fatal("shim failure lost diagnostic", err, logs)
			}
			want := remote.repository + ": " + gitport.ForgeOperatorRemedy + " operation=ls-remote cause=no usable git host key pin; exit_status=128"
			if owned {
				want = `promote repo="origin/team/widget" source="` + strings.Repeat("a", 40) + `" step="policy read" operation="ls-remote" side=forge cache_operation="forge" before record: cause="no usable git host key pin; exit_status=128"`
			} else {
				want = gitport.ForgeStatusReason + ": " + want
			}
			if logs[0] != want {
				t.Fatalf("got %q want %q", logs[0], want)
			}
		})
	}
}
