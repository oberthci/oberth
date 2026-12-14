package argojob

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/testwait"
)

func TestHoldOriginalLaunchFailureExitsWithoutHold(t *testing.T) {
	for _, kind := range []string{"missing", "permission", "interpreter"} {
		t.Run(kind, func(t *testing.T) {
			r, _ := testHoldRuntime(t)
			r.after = func(time.Duration) <-chan time.Time { t.Fatal("launch failure entered a hold"); return nil }
			if code := r.run(t.Context(), []string{brokenLaunchCommand(t, kind)}, HoldIO{Out: io.Discard, Err: io.Discard}); code != 127 {
				t.Fatal("launch failure lost authored exit", code)
			}
		})
	}
}

func brokenLaunchCommand(t *testing.T, kind string) string {
	t.Helper()
	command := filepath.Join(t.TempDir(), "tool")
	if kind == "missing" {
		return command
	}
	mode := os.FileMode(0600)
	if kind == "interpreter" {
		mode = 0700
	}
	if err := testwait.WriteExecutable(command, []byte("#!/missing-interpreter\n"), mode); err != nil {
		t.Fatal(err)
	}
	return command
}

func TestHoldCanceledLaunchFailureDoesNotHold(t *testing.T) {
	r, _ := testHoldCommandRuntime(t)
	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM
	r.signals = signals
	if code := r.run(t.Context(), []string{filepath.Join(t.TempDir(), "missing")}, HoldIO{Out: io.Discard, Err: io.Discard}); code != 127 {
		t.Fatal("canceled launch changed its exit", code)
	}
}
