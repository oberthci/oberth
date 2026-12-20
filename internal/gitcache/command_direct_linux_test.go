package gitcache

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/testwait"
)

// A read starts Git itself, not another copy of the server binary. Only a
// command with hooks pays for a supervisor.
func TestOnlyHookedGitHasSupervisor(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "git")
	git, err := exec.LookPath(cmp.Or(os.Getenv("OBERTH_TEST_GIT"), "git"))
	if err != nil {
		t.Fatal(err)
	}
	git, err = filepath.Abs(git)
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf '%s\\n' \"$PPID\" > parent.pid\nexec '" + strings.ReplaceAll(git, "'", "'\\''") + "' \"$@\"\n"
	if err := testwait.WriteExecutable(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c, err := New(t.Context(), Config{Root: t.TempDir(), Scratch: t.TempDir(), Binary: binary})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	repo := "origin/team/widget"
	if err := c.Init(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	p, err := c.path(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name       string
		supervised bool
		run        func(context.Context) error
	}{
		{"list refs", false, func(ctx context.Context) error { _, err := c.ListRefs(ctx, repo); return err }},
		{"read objects", false, func(ctx context.Context) error {
			return c.batch(ctx, p, func(io.Writer, io.Reader) error { return nil })
		}},
		{"hooks", true, func(ctx context.Context) error {
			return c.run(ctx, command{dir: p, args: []string{"for-each-ref"}, hooks: true})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if supervised := gitParent(t, p, test.run) != os.Getpid(); supervised != test.supervised {
				t.Fatalf("Git started through another process: %v, want %v", supervised, test.supervised)
			}
		})
	}
}

// Returns the parent process the fixture Git recorded for one command.
func gitParent(t *testing.T, store string, run func(context.Context) error) int {
	t.Helper()
	record := filepath.Join(store, "parent.pid")
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	return parent
}

func TestDirectGitKeepsExitWhenCanceledDuringOutputDrain(t *testing.T) {
	for _, tc := range []struct {
		name       string
		script     string
		cancelLate bool
		wantExit   int
	}{
		{name: "success", script: "printf ready", cancelLate: true},
		{name: "failure", script: "printf ready; exit 7", cancelLate: true, wantExit: 7},
		{name: "running", script: "printf ready; read line", wantExit: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stop := testwait.Context(t)
			defer stop()
			ctx, cancel := context.WithCancelCause(ctx)
			defer cancel(nil)
			cause := errors.New("caller canceled")
			cmd := exec.Command("/bin/sh", "-c", tc.script)
			configureOwnedCommand(cmd)
			input, holdOpen, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			defer holdOpen.Close()
			cmd.Stdin = input
			cmd.Stdout = gitOutputWriter(func(data []byte) (int, error) {
				if tc.cancelLate {
					if err := waitForGitExitDuringDrain(ctx, cmd.Process); err != nil {
						return 0, err
					}
				}
				cancel(cause)
				return len(data), nil
			})
			err = runDirectGit(ctx, cmd)
			assertDirectGitExit(t, err, tc.wantExit, cause)
		})
	}
}

type gitOutputWriter func([]byte) (int, error)

func (w gitOutputWriter) Write(data []byte) (int, error) { return w(data) }

func waitForGitExitDuringDrain(ctx context.Context, process *os.Process) error {
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		// Cmd.Wait reaps the process before waiting for this writer.
		if err := process.Signal(syscall.Signal(0)); err != nil {
			if errors.Is(err, os.ErrProcessDone) {
				return nil
			}
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func assertDirectGitExit(t *testing.T, err error, wantExit int, cause error) {
	t.Helper()
	if errors.Is(err, cause) != (wantExit == -1) {
		t.Fatal("cancellation cause disagrees with which operation finished first", err)
	}
	if wantExit == 0 {
		if err != nil {
			t.Fatal("late cancellation changed a successful exit", err)
		}
		return
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != wantExit {
		t.Fatalf("want exit %d, got %v", wantExit, err)
	}
}
