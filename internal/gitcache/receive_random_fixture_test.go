//go:build linux

package gitcache_test

import (
	"bytes"
	"io"
	"maps"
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
	packs   rsPacks
	refs    map[string]string
}

func rsNewFixture(t *testing.T) rsFixture {
	t.Helper()
	fixture := rsFixture{base: gittest.New(t)}
	for i, name := range []string{"next", "racing", "follow"} {
		fixture.base.Write(t, name+".txt", []byte(name+"\n"))
		fixture.commits[i] = fixture.base.CommitFile(t, name)
	}
	fixture.packs = make(rsPacks)
	// Each seed sends the same objects. The multi-ref push names next twice.
	for _, roots := range [][]string{{fixture.commits[0]}, {fixture.commits[1]}, {fixture.commits[2]}, {fixture.commits[0], fixture.commits[0]}} {
		fixture.packs[strings.Join(roots, "\n")] = receivePack(t, fixture.base, roots)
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
	fixture.refs = rsRefs(t, fixture.base)
	return fixture
}

type rsPacks map[string][]byte

func (p rsPacks) input(t *testing.T, updates []gitcache.RefUpdate) []byte {
	t.Helper()
	return receivePacket(updates, nil, func(roots []string) []byte {
		pack, ok := p[strings.Join(roots, "\n")]
		if !ok {
			t.Fatalf("no fixture pack for %v", roots)
		}
		return pack
	})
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
	second.Git(t, second.Store(), "pack-refs", "--all")
	for _, other := range []*gittest.Fixture{second, fixture.base} {
		if got := rsRefs(t, other); !maps.Equal(got, fixture.refs) {
			t.Fatalf("starting refs changed: got %v, want %v", got, fixture.refs)
		}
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

func TestReceiveRandomStopSetupReusesPacks(t *testing.T) {
	fixture := rsNewFixture(t)
	wantGit := *fixture.base
	noPack := filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\nif [ \"$1\" = pack-objects ]; then exit 90; fi\nexec " + shellQuote(wantGit.Binary) + " \"$@\"\n"
	if err := testwait.WriteExecutable(noPack, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	fixture.base.Binary = noPack
	for _, sc := range []rsScenario{{Shape: "delete"}, {Shape: "multi"}, {Race: true}} {
		sc.Damage = "none"
		run := rsSetup(t, fixture, sc)
		for i, path := range run.inputs {
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want, err := io.ReadAll(receiveBatchInput(t, &wantGit, run.pushes[i], nil))
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("push %d for %+v changed its packet: %v", i, sc, err)
			}
		}
		if problems, _ := run.followUp(t, rsOpen(t, run.cfg), run.observe(t)); len(problems) != 0 {
			t.Fatal(problems)
		}
	}
}
