package gitcache

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/utils/clock"
)

// Every push is one pack, so its flushes do not grow with its commits.
func TestPushFlushesDoNotGrowWithCommits(t *testing.T) {
	cache, source := durabilityCache(t)
	tree := durabilityOutput(t, cache, source, "mktree")
	flushes := make(map[int]int)
	for _, commits := range []int{1, 20} {
		args := []string{"commit-tree", tree}
		var commit string
		for i := range commits {
			commit = durabilityOutput(t, cache, source, append(args, "-m", fmt.Sprint(i))...)
			args = []string{"commit-tree", tree, "-p", commit}
		}
		durabilityOutput(t, cache, source, "update-ref", "refs/heads/main", commit)
		store := t.TempDir()
		durabilityOutput(t, cache, store, "init", "--bare", "--object-format=sha1")
		flushes[commits] = durabilityFlushes(t, cache, command{
			dir: store, args: []string{"receive-pack", "--stateless-rpc", "."},
			input: durabilityPush(t, cache, source, commit),
		})
		if loose := durabilityOutput(t, cache, store, "count-objects"); !strings.HasPrefix(loose, "0 objects") {
			t.Errorf("push of %d commits left loose objects: %s", commits, loose)
		}
	}
	if flushes[1] == 0 || flushes[1] != flushes[20] {
		t.Fatalf("flushes of a push with 1 and 20 commits: %v", flushes)
	}
}

// A refresh, a fetch and an export write one file per ref into a scratch
// repository. Flushing each would cost one flush per ref on every read.
func TestOnlyLastingRefsAreFlushed(t *testing.T) {
	cache, store := durabilityCache(t)
	commit := durabilityOutput(t, cache, store, "commit-tree", durabilityOutput(t, cache, store, "mktree"), "-m", "fixture")
	scratch := filepath.Join(cache.config.Scratch, "oberth-export-fetch-1")
	if err := os.Mkdir(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	durabilityOutput(t, cache, scratch, "init", "--bare", "--object-format=sha1")
	alternates := filepath.Join(scratch, "objects", "info", "alternates")
	if err := os.WriteFile(alternates, []byte(filepath.Join(store, "objects")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	upload := pinCommand(store, "upload-1", []string{commit})
	upload.transient = true
	for name, pin := range map[string]struct {
		command command
		flushed bool
	}{
		"run pin in the store": {pinCommand(store, "run-1", []string{commit}), true},
		"upload pin":           {upload, false},
		"scratch repository":   {pinCommand(scratch, "run-1", []string{commit}), false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := durabilityFlushes(t, cache, pin.command); (got > 0) != pin.flushed {
				t.Errorf("flushes: %d", got)
			}
			if got := durabilityOutput(t, cache, pin.command.dir, "rev-parse", pin.command.refWrites[0]); got != commit {
				t.Errorf("pin: %q", got)
			}
		})
	}
}

func TestMirrorRefWritesDoNotFlushEachRef(t *testing.T) {
	cache, store := durabilityCache(t)
	tree := durabilityOutput(t, cache, store, "mktree")
	commit := durabilityOutput(t, cache, store, "commit-tree", tree, "-m", "fixture")
	for _, count := range []int{1, 8190} {
		var tx strings.Builder
		for i := range count {
			fmt.Fprintf(&tx, "update refs/oberth/upstream/heads/round%d-%04d %s\n", count, i, commit)
		}
		write := command{dir: store, args: []string{"update-ref", "--stdin"}, input: strings.NewReader(tx.String())}
		start := (clock.RealClock{}).Now()
		flushes := durabilityFlushes(t, cache, mirrorRefCommand(write))
		t.Logf("%d refs: %d Git flushes in %s", count, flushes, (clock.RealClock{}).Since(start))
		if flushes != 0 {
			t.Errorf("%d mirrored refs requested %d individual flushes", count, flushes)
		}
	}
}

// A mirror deletion rewrites packed-refs, which also holds packed run pins and
// accepted heads, so its rewrite is flushed before it replaces the old file.
func TestMirrorDeletionFlushesPackedRefs(t *testing.T) {
	cache, store := durabilityCache(t)
	commit := durabilityOutput(t, cache, store, "commit-tree", durabilityOutput(t, cache, store, "mktree"), "-m", "fixture")
	durabilityOutput(t, cache, store, "update-ref", "refs/oberth/upstream/heads/gone", commit)
	durabilityOutput(t, cache, store, "update-ref", "refs/heads/accepted", commit)
	durabilityOutput(t, cache, store, "pack-refs", "--all")
	write := refTransactionCommand(store, []RefUpdate{{Ref: "refs/oberth/upstream/heads/gone", OldSHA: commit}})
	if flushes := durabilityFlushes(t, cache, mirrorRefCommand(write)); flushes == 0 {
		t.Error("a mirror deletion replaced packed-refs without a flush")
	}
	if got := durabilityOutput(t, cache, store, "rev-parse", "refs/heads/accepted"); got != commit {
		t.Fatalf("packed accepted head: %q", got)
	}
}

func durabilityCache(t *testing.T) (*Cache, string) {
	t.Helper()
	binary := os.Getenv("OBERTH_TEST_GIT")
	if binary == "" {
		binary = "git"
	}
	cache := &Cache{config: Config{Root: t.TempDir(), Scratch: t.TempDir(), Binary: binary}}
	if err := writeManagedConfig(&cache.config); err != nil {
		t.Fatal(err)
	}
	store := t.TempDir()
	durabilityOutput(t, cache, store, "init", "--bare", "--object-format=sha1")
	return cache, store
}

func durabilityOutput(t *testing.T, cache *Cache, dir string, args ...string) string {
	t.Helper()
	return strings.TrimSpace(string(durabilityFixtureGit(t, cache, dir, args...)))
}

// durabilityFlushes counts what Git and its children ask the disk to flush.
func durabilityFlushes(t *testing.T, cache *Cache, operation command) int {
	t.Helper()
	trace := filepath.Join(t.TempDir(), "trace.jsonl")
	operation.env = []string{"GIT_TRACE2_EVENT=" + trace}
	cmd, detail := cache.nativeCommand(operation, &commandProgress{}, func(error) {})
	cmd.ExtraFiles = nil
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s: %v: %s", operation.args[0], err, detail.String())
	}
	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for line := range strings.Lines(string(data)) {
		var event struct {
			Event, Category string
			Count           int
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if event.Event == "counter" && event.Category == "fsync" {
			total += event.Count
		}
	}
	return total
}
