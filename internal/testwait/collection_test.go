package testwait

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCollectionWindowIsAQuarterOfTheTimeLeft(t *testing.T) {
	parent := time.Now().Add(time.Minute) //nolint:forbidigo // Model a launcher deadline one real minute away.
	if deadline, ok := t.Deadline(); ok && deadline.Before(parent) {
		t.Skip("test deadline is closer than the modelled launcher deadline")
	}
	t.Setenv(DeadlineEnv, strconv.FormatInt(parent.UnixNano(), 10))
	if got := CollectionWindow(t); got > 15*time.Second || got < 14*time.Second {
		t.Fatalf("collection window = %s; want a quarter of the minute left", got)
	}
}

func TestCollectionExpiryFailsTheTestAtItsOwnDeadline(t *testing.T) {
	if os.Getenv("OBERTH_COLLECTION_WINDOW_EXPIRES") == "1" {
		// A collection whose stop signal never comes.
		ctx, cancel := Collection(t)
		defer cancel()
		<-ctx.Done()
		return
	}
	// The child's 40 s deadline gives a 10 s window: it fails with the window
	// message long before the binary's own deadline and its timeout panic.
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCollectionExpiryFailsTheTestAtItsOwnDeadline$", "-test.count=1", "-test.timeout=40s")
	cmd.Env = append(os.Environ(), "OBERTH_COLLECTION_WINDOW_EXPIRES=1", DeadlineEnv+"=")
	started := time.Now() //nolint:forbidigo // The child runs on the real clock.
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(started) //nolint:forbidigo // The child runs on the real clock.
	if err == nil || !strings.Contains(string(out), "expired before its stop signal") || strings.Contains(string(out), "test timed out") || elapsed > 30*time.Second {
		t.Fatal("an expired collection window did not fail at its own deadline", elapsed, err, string(out))
	}
}
