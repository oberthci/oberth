package argojob

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"k8s.io/utils/clock"
)

func TestHoldScanRetriesBeforeDispatch(t *testing.T) {
	for _, failures := range []int{1, 2, 3} {
		t.Run(fmt.Sprint(failures), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkHoldScanRetries(t, failures) })
		})
	}
}

func checkHoldScanRetries(t *testing.T, failures int) {
	t.Helper()
	calls := 0
	r := holdRuntime{now: (clock.RealClock{}).Now, env: func(string) string { return "" }, quiesce: func(ctx context.Context) error {
		calls++
		return sweepHoldProcesses(ctx, func(context.Context) (string, error) {
			if calls <= failures {
				return "", syscall.EACCES
			}
			return "", nil
		})
	}}
	o := newHoldOwner(t.Context(), r, holdConfig{uid: "uid", ttl: 20 * time.Minute}, 7)
	defer o.close()
	started := (clock.RealClock{}).Now()
	_, frame, _, _ := o.admit(t.Context(), fixRequest(1, "resume"))
	if calls != min(failures+1, 3) {
		t.Fatalf("scan attempts = %d, want %d", calls, min(failures+1, 3))
	}
	if elapsed := (clock.RealClock{}).Now().Sub(started); elapsed != time.Duration(calls-1)*500*time.Millisecond {
		t.Fatal("unexpected retry pacing", elapsed)
	}
	if failures < 3 {
		if frame.Type != "rerunning" || len(o.dispatch) != 1 {
			t.Fatal("transient scan failure refused first resume", frame)
		}
		return
	}
	if len(o.dispatch) != 0 {
		t.Fatal("persistent scan failure dispatched")
	}
	checkRetryableScanFrame(t, frame)
}

func checkRetryableScanFrame(t *testing.T, frame holdFrame) {
	t.Helper()
	if frame.Type != "refused" || !strings.Contains(frame.Reason, "retry") || len(frame.Reason) > 40 || frame.Detail != syscall.EACCES.Error() {
		t.Fatal("persistent scan failure lost retryable diagnosis", frame)
	}
}

func TestHoldScanRetryHonorsBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		o := &holdOwner{runtime: holdRuntime{quiesce: func(ctx context.Context) error {
			calls++
			<-ctx.Done()
			return holdProcessFailure("hold scan unavailable; retry resume", "permission denied")
		}}}
		started := (clock.RealClock{}).Now()
		err := o.quiesce(t.Context())
		if calls != 1 || (clock.RealClock{}).Now().Sub(started) != 2*time.Second || publicerr.Classify(err).Detail != "permission denied" {
			t.Fatal("scan retry exceeded budget or lost last error", calls, (clock.RealClock{}).Now().Sub(started), err)
		}
	})
}

func TestHoldScanRetryCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		o := &holdOwner{runtime: holdRuntime{quiesce: func(context.Context) error {
			calls++
			cancel()
			return holdProcessFailure("hold scan unavailable; retry resume", "permission denied")
		}}}
		err := o.quiesce(ctx)
		if calls != 1 || publicerr.Classify(err).Detail != "permission denied" {
			t.Fatal("canceled cleanup retried or lost cause", calls, err)
		}
	})
}

func TestCaptureRetriesScanFailure(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "source")
	if err := os.WriteFile(path, []byte("before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := assistpatch.SnapshotRoot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		r := holdRuntime{sourceRoot: root, now: (clock.RealClock{}).Now, env: func(string) string { return "" }, quiesce: func(context.Context) error {
			calls++
			if calls < 3 {
				return holdProcessFailure("hold scan unavailable; retry resume", "permission denied")
			}
			return nil
		}}
		o := newHoldOwner(t.Context(), r, holdConfig{uid: "uid", ttl: 20 * time.Minute}, 7)
		defer o.close()
		o.snapshot = snapshot
		o.gitIndex, err = assistpatch.SaveGitIndex(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		o.manifest.Tracked = []string{"source"}
		value, err := o.patchValue(t.Context(), "capture")
		if err != nil || calls != 3 || !o.captured {
			t.Fatal("capture refused transient scan failure", calls, err)
		}
		capture := value.(assistpatch.Capture)
		if string(capture.Changes["source"].File.Data) != "fixed\n" || len(o.dispatch) != 0 {
			t.Fatal("capture lost edited source or dispatched", capture)
		}
	})
}

func TestHoldScanRefusalReasonRetryable(t *testing.T) {
	err := sweepHoldProcesses(t.Context(), func(context.Context) (string, error) { return "", syscall.EACCES })
	failure := publicerr.Classify(err)
	if !strings.Contains(failure.Reason(), "retry") || len(failure.Reason()) > 40 || failure.Detail != syscall.EACCES.Error() {
		t.Fatal("scan refusal reason must be retryable and retain cause", failure)
	}
}

func TestHoldScanRetryDoesNotRetrySurvivors(t *testing.T) {
	calls := 0
	o := &holdOwner{runtime: holdRuntime{quiesce: func(context.Context) error {
		calls++
		return holdProcessFailure("hold processes remain", "pid=42 state=D signal=sent")
	}}}
	err := o.quiesce(t.Context())
	if calls != 1 || publicerr.Classify(err).Reason() != "hold processes remain" {
		t.Fatal("survivor refusal changed", calls, err)
	}
}
