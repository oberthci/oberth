package gitcache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/testwait"
)

const sharedRepository = "origin/team/widget"

// sharedFailure is a cache over a local forge whose first clone or forge
// fetch waits at a gate once armed, so a second caller can join it.
type sharedFailure struct {
	c     *Cache
	root  string
	forge string
	now   time.Time
	mu    sync.Mutex
	lines []string
}

func newSharedFailure(t *testing.T, seeded bool) *sharedFailure {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	s := &sharedFailure{root: t.TempDir(), now: time.Unix(2000000000, 0)}
	s.forge = filepath.Join(s.root, "forge.git")
	if seeded {
		seedSharedForge(t, git, s.root, s.forge)
	}
	wrapper := filepath.Join(s.root, "git")
	body := "#!/bin/sh\ncase \" $* \" in *\" clone \"*|*\" fetch \"*)\n" +
		"  if [ -e '" + s.root + "/armed' ]; then : > '" + s.root + "/started'; while [ ! -e '" + s.root + "/release' ]; do sleep 0.01; done; fi;;\nesac\n" +
		"exec '" + git + "' \"$@\"\n"
	if err := testwait.WriteExecutable(wrapper, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	s.c, err = New(t.Context(), Config{
		Root: filepath.Join(s.root, "cache"), Scratch: t.TempDir(), Binary: wrapper,
		Now: func() time.Time { return s.now },
		Log: func(reason, detail string) {
			if reason == gitport.ForgeStatusReason {
				s.log("cache: " + reason + ": " + detail)
			}
		},
		Upstream: func(context.Context, string) (Remote, error) {
			return Remote{URL: s.forge, DefaultBranch: "refs/heads/main", RepositoryID: 1}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.c.Close() })
	return s
}

func seedSharedForge(t *testing.T, git, root, forge string) {
	t.Helper()
	work := filepath.Join(root, "work")
	for _, args := range [][]string{
		{"init", "--bare", "--initial-branch=main", forge},
		{"init", "--initial-branch=main", work},
		{"-C", work, "-c", "user.name=fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "fixture"},
		{"-C", work, "push", forge, "main"},
	} {
		if out, err := exec.CommandContext(t.Context(), git, args...).CombinedOutput(); err != nil {
			t.Fatal(args, err, string(out))
		}
	}
}

func (s *sharedFailure) log(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append(s.lines, line)
}

func (s *sharedFailure) logged() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.lines...)
}

// owner is a promotion caller's diagnostic owner, as the service makes one.
func (s *sharedFailure) owner(ctx context.Context, name string) context.Context {
	failure := gitport.PromotionFailure{Repository: sharedRepository, Source: strings.Repeat("a", 40), Stage: name}
	failure.Report = func(err *gitport.UnavailableError) { s.log(name + ": " + failure.Diagnostic(err).Error()) }
	return gitport.WithPromotionFailure(ctx, failure)
}

// joining is two callers of one shared transfer. A non-nil leave ends the
// first caller's wait before the gate opens.
type joining struct {
	first, second func() error
	leave         context.CancelFunc
}

// join runs first and then second, once first holds key's transfer at the
// gate, releases the gate and returns both callers' errors.
func (s *sharedFailure) join(t *testing.T, key string, callers joining) [2]error {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.root, "armed"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	go func() { firstDone <- callers.first() }()
	waitForFile(t, filepath.Join(s.root, "started"))
	s.c.transfers.mu.Lock()
	shared := s.c.transfers.running[key]
	s.c.transfers.mu.Unlock()
	if shared == nil {
		t.Fatal("the first caller started no shared transfer", key)
	}
	go func() { secondDone <- callers.second() }()
	joined(t, s.c, shared)
	var firstErr error
	if callers.leave != nil {
		callers.leave()
		firstErr = <-firstDone
	}
	if err := os.WriteFile(filepath.Join(s.root, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if callers.leave == nil {
		firstErr = <-firstDone
	}
	return [2]error{firstErr, <-secondDone}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		select {
		case <-deadline:
			t.Fatal("the transfer did not reach its gate", path)
		case <-tick.C:
		}
	}
}

// checkSharedFailure requires one failure for both callers, its one line
// written under the starter (its promotion owner, else the cache log) and
// already claimed, so a joined promotion caller writes no second line.
func (s *sharedFailure) checkShared(t *testing.T, owned bool, operation string, got [2]error) {
	t.Helper()
	var a, b *gitport.UnavailableError
	if !errors.As(got[0], &a) || !errors.As(got[1], &b) || a != b {
		t.Fatal("the callers did not share one failure", got)
	}
	if a.ClaimLog() {
		t.Fatal("the shared failure's line was left for a joined caller")
	}
	lines := s.logged()
	want := "cache: " + gitport.ForgeStatusReason + ": " + sharedRepository + ": "
	if owned {
		want = "starter: promote "
	}
	if len(lines) != 1 || !strings.HasPrefix(lines[0], want) || !strings.Contains(lines[0], "operation="+operation) && !strings.Contains(lines[0], `operation="`+operation+`"`) {
		t.Fatalf("shared failure lines %q; want one starting %q for %s", lines, want, operation)
	}
}

func TestJoinedFirstCloneFailureLogsOnceUnderStarter(t *testing.T) {
	for _, owned := range []bool{true, false} {
		t.Run(fmt.Sprint("starter owned=", owned), func(t *testing.T) {
			s := newSharedFailure(t, false)
			p, err := s.c.path(sharedRepository)
			if err != nil {
				t.Fatal(err)
			}
			starter := t.Context()
			if owned {
				starter = s.owner(starter, "starter")
			}
			joiner := s.owner(t.Context(), "joiner")
			got := s.join(t, p, joining{
				first:  func() error { return s.c.Init(starter, sharedRepository) },
				second: func() error { return s.c.Init(joiner, sharedRepository) },
			})
			s.checkShared(t, owned, "clone", got)
		})
	}
}

// offlineFetch is a cache whose next refresh fetch reaches an offline forge.
func offlineFetch(t *testing.T) (*sharedFailure, string) {
	t.Helper()
	s := newSharedFailure(t, true)
	if err := s.c.Init(t.Context(), sharedRepository); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(s.forge, s.forge+".offline"); err != nil {
		t.Fatal(err)
	}
	s.now = s.now.Add(time.Minute)
	p, err := s.c.path(sharedRepository)
	if err != nil {
		t.Fatal(err)
	}
	return s, p + "/fetch"
}

func (s *sharedFailure) refresh(ctx context.Context) func() error {
	return func() error {
		_, err := s.c.refreshQuietly(ctx, sharedRepository, false)
		return err
	}
}

func TestJoinedFetchFailureLogsOnceUnderStarter(t *testing.T) {
	for _, owned := range []bool{true, false} {
		t.Run(fmt.Sprint("starter owned=", owned), func(t *testing.T) {
			s, key := offlineFetch(t)
			starter := t.Context()
			if owned {
				starter = s.owner(starter, "starter")
			}
			joiner := s.owner(t.Context(), "joiner")
			got := s.join(t, key, joining{first: s.refresh(starter), second: s.refresh(joiner)})
			s.checkShared(t, owned, "fetch", got)
		})
	}
}

// A promotion that started the fetch and stopped waiting logs its own wait
// line, as the service does, and the fetch's later failure still logs once,
// under it; the caller still waiting adds no line.
func TestFetchFailureAfterStarterLeftLogsOnceUnderStarter(t *testing.T) {
	s, key := offlineFetch(t)
	waiting, leave := context.WithCancel(t.Context())
	defer leave()
	starter := s.owner(waiting, "starter")
	joiner := s.owner(t.Context(), "joiner")
	got := s.join(t, key, joining{first: s.refresh(starter), second: s.refresh(joiner), leave: leave})
	var wait, failure *gitport.UnavailableError
	if !errors.As(got[0], &wait) || !errors.As(got[1], &failure) || wait == failure || failure.Command != "fetch" {
		t.Fatal("the leaving starter and the waiting caller got the wrong outcomes", got)
	}
	gitport.PromotionFailureFrom(starter).Log(wait)
	gitport.PromotionFailureFrom(joiner).Log(failure)
	lines := s.logged()
	if len(lines) != 2 || starterLines(lines, `cause="operation cancelled"`) != 1 || starterLines(lines, `operation="fetch"`) != 1 {
		t.Fatalf("lines %q; want the starter's wait line and the fetch failure once, both under the starter", lines)
	}
}

func starterLines(lines []string, marker string) int {
	n := 0
	for _, line := range lines {
		if strings.HasPrefix(line, "starter: ") && strings.Contains(line, marker) {
			n++
		}
	}
	return n
}
