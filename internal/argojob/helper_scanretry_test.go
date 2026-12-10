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
		return sweepHoldProcesses(ctx, func(context.Context) (string, error) {
			calls++
			if calls <= failures {
				return "", syscall.EACCES
			}
			return "", nil
		})
	}}
	o := newHoldOwner(t.Context(), r, holdConfig{uid: "uid", ttl: 20 * time.Minute, notice: 20 * time.Minute}, 7)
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
		started := (clock.RealClock{}).Now()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		err := sweepHoldProcesses(ctx, func(ctx context.Context) (string, error) {
			calls++
			<-ctx.Done()
			return "", syscall.EACCES
		})
		if calls != 1 || (clock.RealClock{}).Now().Sub(started) != 2*time.Second || publicerr.Classify(err).Detail != "permission denied" {
			t.Fatal("scan retry exceeded budget or lost last error", calls, err)
		}
	})
}

func TestHoldScanRetryCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		err := sweepHoldProcesses(ctx, func(context.Context) (string, error) {
			calls++
			cancel()
			return "", syscall.EACCES
		})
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
		r := holdRuntime{sourceRoot: root, now: (clock.RealClock{}).Now, env: func(string) string { return "" }, quiesce: func(ctx context.Context) error {
			return sweepHoldProcesses(ctx, func(context.Context) (string, error) {
				calls++
				if calls < 3 {
					return "", syscall.EACCES
				}
				return "", nil
			})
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
	synctest.Test(t, func(t *testing.T) {
		err := sweepHoldProcesses(t.Context(), func(context.Context) (string, error) { return "", syscall.EACCES })
		failure := publicerr.Classify(err)
		if !strings.Contains(failure.Reason(), "retry") || len(failure.Reason()) > 40 || failure.Detail != syscall.EACCES.Error() {
			t.Fatal("scan refusal reason must be retryable and retain cause", failure)
		}
	})
}

func TestHoldScanRetryPreservesExpiredObservation(t *testing.T) {
	for _, observation := range []string{"", "pid=42 state=S signal=sent"} {
		t.Run(observation, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			o := &holdOwner{runtime: holdRuntime{quiesce: func(context.Context) error {
				return sweepHoldProcesses(ctx, func(context.Context) (string, error) {
					calls++
					cancel()
					return observation, nil
				})
			}}}
			err := o.quiesce(t.Context())
			if calls != 1 || !strings.Contains(publicerr.Classify(err).Detail, "Last observation: "+observation) {
				t.Fatal("expired scan lost its observation or retried", calls, err)
			}
		})
	}
}

func TestHoldScanRetryKeepsPublicCause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		err := sweepHoldProcesses(t.Context(), func(context.Context) (string, error) {
			calls++
			return "", holdProcessFailure("hold scan unavailable; retry resume", "Open container procfs: permission denied")
		})
		failure := publicerr.Classify(err)
		if calls != 3 || failure.Detail != "Open container procfs: permission denied" {
			t.Fatal("procfs open retry lost its public cause", calls, err)
		}
	})
}

// Expire after the retry wait, immediately before the next scan can begin.
type holdScanDeadlineNextSweep struct {
	context.Context
	cancel context.CancelFunc
	waited bool
}

func (c *holdScanDeadlineNextSweep) Done() <-chan struct{} {
	c.waited = true
	return c.Context.Done()
}

func (c *holdScanDeadlineNextSweep) Err() error {
	if c.waited {
		c.cancel()
	}
	return c.Context.Err()
}

func TestHoldScanRetryKeepsErrorAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		deadline := &holdScanDeadlineNextSweep{Context: ctx, cancel: cancel}
		calls := 0
		err := sweepHoldProcesses(deadline, func(context.Context) (string, error) {
			calls++
			return "", syscall.EACCES
		})
		if calls != 1 || publicerr.Classify(err).Detail != syscall.EACCES.Error() {
			t.Fatal("budget expiry lost the failed scan's cause", calls, err)
		}
	})
}
