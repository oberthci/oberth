//go:build linux

package gitcache_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/testwait"
)

// Two fixtures initialize together, as in the random-stop batches. Each writes
// executable wrappers while the other can fork a Git command.
func TestReceiveRandomStopFixtureInit(t *testing.T) {
	for i := range 2 {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			f := gittest.New(t)
			control := rsControl(t, f, false)
			cfg := rsConfig(f, control)
			cfg.Log = func(reason, detail string) { t.Logf("%s: %s", reason, detail) }
			c := rsOpen(t, cfg)
			if err := c.Init(t.Context(), gittest.Repository); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// rsFixture builds the identical commit graph and pristine cache once per batch.
// Every scenario copies it into its own root before changing refs, hooks
// or repository files.
type rsFixture struct {
	base    *gittest.Fixture
	commits [3]string
}

func rsNewFixture(t *testing.T) rsFixture {
	t.Helper()
	fixture := rsFixture{base: gittest.New(t)}
	for i, name := range []string{"next", "racing", "follow"} {
		fixture.base.Write(t, name+".txt", []byte(name+"\n"))
		fixture.commits[i] = fixture.base.CommitFile(t, name)
	}
	// Initial cloning and ref setup happen before stops are armed. Repeating
	// them for every seed adds Git processes without exercising another case.
	cfg := rsConfig(fixture.base, "")
	cfg.Binary, cfg.HookBinary = fixture.base.Binary, ""
	c, err := gitcache.New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"topic", "old"} {
		fixture.base.Git(t, fixture.base.Store(), "update-ref", "refs/heads/"+ref, fixture.base.Commit)
	}
	return fixture
}

func (f rsFixture) copy(t *testing.T) *gittest.Fixture {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(f.base.Root)); err != nil {
		t.Fatal(err)
	}
	return &gittest.Fixture{Root: root, Work: filepath.Join(root, "author"), Bare: filepath.Join(root, "upstream.git"),
		Binary: f.base.Binary, Commit: f.base.Commit}
}

// rsControl writes the run's wrappers, killer and (for native stops) the
// package's rename fault library.
func rsControl(t *testing.T, f *gittest.Fixture, native bool) string {
	t.Helper()
	control := filepath.Join(f.Root, "ctl")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"git": rsGitWrapper(control, f.Binary), "hook": rsHookWrapper(control, binary), "killer.py": rsKiller}
	if native {
		image, err := nativeFaultImage()
		if err != nil {
			t.Fatal(err)
		}
		files["fault.so"] = string(image)
	}
	if err = os.Mkdir(control, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err = testwait.WriteExecutable(filepath.Join(control, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return control
}

func TestReceiveRandomStopFixtureCopies(t *testing.T) {
	fixture := rsNewFixture(t)
	first, second := fixture.copy(t), fixture.copy(t)
	if first.Root == second.Root || first.Root == fixture.base.Root || second.Root == fixture.base.Root {
		t.Fatal("scenarios share a writable repository")
	}
	first.Git(t, first.Bare, "update-ref", "-d", "refs/heads/main")
	first.Git(t, first.Store(), "update-ref", "-d", "refs/heads/topic")
	first.Write(t, "next.txt", []byte("scenario-only\n"))
	for _, other := range []*gittest.Fixture{second, fixture.base} {
		if got := other.Git(t, other.Store(), "rev-parse", "refs/heads/topic", "refs/heads/old", "refs/heads/main"); got != strings.Repeat(other.Commit+"\n", 2)+other.Commit {
			t.Fatal("a scenario changed another initialized cache", got)
		}
		if got := other.Git(t, other.Bare, "rev-parse", "refs/heads/main"); got != other.Commit {
			t.Fatal("a scenario changed another fixture's refs", got)
		}
		body, err := os.ReadFile(filepath.Join(other.Work, "next.txt"))
		if err != nil || string(body) != "next\n" {
			t.Fatalf("a scenario changed another fixture's worktree: %q, %v", body, err)
		}
		if got := other.Git(t, other.Work, "rev-parse", "HEAD"); got != fixture.commits[2] {
			t.Fatal("copied commit graph changed", got)
		}
	}
}

func TestReceiveRandomStopBatchReleasesFixture(t *testing.T) {
	parent := filepath.Dir(t.TempDir())
	rsBatch(t, &rsStats{}, false, []uint64{2})
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("batch retained %d fixture directories until the whole soak ends", len(entries)-1)
	}
}
