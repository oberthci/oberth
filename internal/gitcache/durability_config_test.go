package gitcache

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeGitDurabilityConfig(t *testing.T) {
	binary := os.Getenv("OBERTH_TEST_GIT")
	if binary == "" {
		binary = "git"
	}
	cache := Cache{config: Config{Root: t.TempDir(), Binary: binary}}
	if err := writeManagedConfig(&cache.config); err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	durabilityFixtureGit(t, &cache, source, "init", "--bare", "--object-format=sha1")
	tree := strings.TrimSpace(string(durabilityFixtureGit(t, &cache, source, "mktree")))
	commit := strings.TrimSpace(string(durabilityFixtureGit(t, &cache, source, "commit-tree", tree, "-m", "fixture")))
	durabilityFixtureGit(t, &cache, source, "update-ref", "refs/heads/main", commit)
	t.Run("receive-pack", func(t *testing.T) {
		store := t.TempDir()
		durabilityFixtureGit(t, &cache, store, "init", "--bare", "--object-format=sha1")
		var status bytes.Buffer
		assertGitDurabilityTrace(t, &cache, command{
			dir: store, args: []string{"receive-pack", "--stateless-rpc", "."},
			input: durabilityPush(t, &cache, source, commit), output: &status,
		})
		if !strings.Contains(status.String(), "ok refs/heads/main\n") {
			t.Fatalf("push status: %q", status.String())
		}
		if got := durabilityOutput(t, &cache, store, "rev-parse", "refs/heads/main"); got != commit {
			t.Fatalf("received ref points to %s, want %s", got, commit)
		}
		durabilityFixtureGit(t, &cache, store, "fsck", "--full")
	})
	t.Run("fetch", func(t *testing.T) {
		store := t.TempDir()
		durabilityFixtureGit(t, &cache, store, "init", "--bare", "--object-format=sha1")
		assertGitDurabilityTrace(t, &cache, command{dir: store, args: []string{
			"fetch", "--no-auto-maintenance", "--no-write-fetch-head", "--",
			source, "refs/heads/main:refs/heads/fetched",
		}})
	})
}

func durabilityFixtureGit(t *testing.T, cache *Cache, dir string, args ...string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), cache.config.Binary, args...)
	cmd.Dir = dir
	cmd.Env = append(cache.commandEnv(nil),
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=test@example.invalid")
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %v: %s", args, err, diagnostics.String())
	}
	return out
}

func durabilityPush(t *testing.T, cache *Cache, source, commit string) io.Reader {
	t.Helper()
	pack := durabilityFixtureGit(t, cache, source, "pack-objects", "--stdout", "--all")
	update := strings.Repeat("0", len(commit)) + " " + commit + " refs/heads/main\x00report-status\n"
	return io.MultiReader(strings.NewReader(fmt.Sprintf("%04x%s0000", len(update)+4, update)), bytes.NewReader(pack))
}

func assertGitDurabilityTrace(t *testing.T, cache *Cache, operation command) {
	t.Helper()
	trace := filepath.Join(t.TempDir(), "trace.jsonl")
	operation.env = []string{
		"GIT_TRACE2_EVENT=" + trace,
		"GIT_TRACE2_CONFIG_PARAMS=core.fsync",
	}
	cmd, detail := cache.nativeCommand(operation, &commandProgress{}, func(error) {})
	// Exercise the command builder on both platforms. The supervisor is Linux-only.
	cmd.ExtraFiles = nil
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s: %v: %s", operation.args[0], err, detail.String())
	}
	file, err := os.Open(trace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	checkGitDurabilityTrace(t, json.NewDecoder(file))
}

func checkGitDurabilityTrace(t *testing.T, decoder *json.Decoder) {
	t.Helper()
	got := make(map[string]string)
	for {
		var event struct {
			Event, Param, Scope string
			Value               json.RawMessage
		}
		if err := decoder.Decode(&event); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if event.Event == "def_param" && event.Scope == "global" {
			var value string
			if err := json.Unmarshal(event.Value, &value); err != nil {
				t.Fatal(err)
			}
			got[strings.ToLower(event.Param)] = value
		}
	}
	for name, want := range map[string]string{
		"core.fsync": "committed,reference,pack-metadata",
	} {
		if got[name] != want {
			t.Errorf("native Git saw %s=%q, want %q", name, got[name], want)
		}
	}
}
