package gitcache

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/testwait"
)

func TestReceiveHashesOnlyAtReservationBoundary(t *testing.T) {
	t.Parallel()
	c := boundaryCache(t)
	for _, valid := range []bool{false, true} {
		hashes := 0
		c.hookIdentity.hashed = func() { hashes++ }
		r := ReceiveRequest{Repository: "origin/team/widget", Actor: "agent", Fingerprint: "key",
			Input: io.NopCloser(strings.NewReader(""))}
		want := 0
		if valid {
			r.Admission.DefaultBranch = "refs/heads/main"
			want = 1
		}
		err := c.Receive(t.Context(), r)
		if valid {
			var failure *hookFailure
			if !errors.As(err, &failure) {
				t.Fatal("receive did not reach hook installation", err)
			}
		} else {
			var refusal *RefusalError
			if !errors.As(err, &refusal) || refusal.Field != "release admission" {
				t.Fatal("invalid admission was not refused", err)
			}
		}
		if hashes != want {
			t.Fatalf("valid admission %v: got %d content hashes, want %d", valid, hashes, want)
		}
	}
}

// boundaryCache returns a cache whose store stops Receive after hook
// verification, before any native Git command.
func boundaryCache(t *testing.T) *Cache {
	t.Helper()
	root := t.TempDir()
	hook := filepath.Join(root, "hook")
	if err := testwait.WriteExecutable(hook, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	c := &Cache{
		ctx: t.Context(), config: Config{Root: root, HookBinary: hook, AdmissionTimeout: time.Second},
		gates: &repositoryGates{repos: make(map[string]chan struct{})}, activeMu: &sync.Mutex{},
	}
	if err := c.loadHookIdentity(); err != nil {
		t.Fatal(err)
	}
	store, err := c.path("origin/team/widget")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(store, 0700); err != nil {
		t.Fatal(err)
	}
	// This boundary also runs on hosts without Linux process supervision.
	if err = os.WriteFile(filepath.Join(store, "hooks"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	return c
}
