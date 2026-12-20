package gitcache

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	"k8s.io/utils/clock"
)

// Native transport/recording is covered by TestNativeFetchEndingAtItsBoundIsRecorded
// and TestStalledFetchEndsAtTheIdleLimit. Keep caller/transfer deadline ordering
// here: virtual time cannot expire the transfer while the caller is runnable.
func TestFetchEndingAtItsBoundIsRecorded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { checkFetchDeadlineOrder(t, false) })
}

func TestStalledFetchOutlivesCallerBeforeIdleLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { checkFetchDeadlineOrder(t, true) })
}

// A forced look past the wait says the forge copy is still updating once the
// forge answered (its fetch finished and local import work goes on), and that
// the forge did not answer while it stays silent.
func TestForcedFetchWaitSaysWhetherTheForgeAnswered(t *testing.T) {
	for name, answered := range map[string]bool{"answered": true, "silent": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const repo = "origin/team/widget"
				c, p, _, _ := fetchDeadlineFixture(t, false)
				c.budgets.background = time.Hour
				job := c.joinTransfer(p+"/fetch", nil, func(ctx context.Context, sending *atomic.Bool) outcome {
					sending.Store(answered)
					<-ctx.Done()
					return outcome{err: ctx.Err()}
				}, noEnd)
				at := c.config.Now()
				_, err := c.refreshQuietly(t.Context(), repo, true)
				var outage *gitport.UnavailableError
				forge := errors.As(err, &outage) && outage.Op == "forge"
				unfinished := publicerr.Classify(err).Reason() == gitport.FetchUnfinishedReason
				if answered && (forge || !unfinished) || !answered && (!forge || unfinished) {
					t.Fatalf("forced fetch wait with answered=%v reported %v", answered, err)
				}
				if elapsed := c.config.Now().Sub(at); elapsed != gitport.ForgeWaitLimit {
					t.Fatalf("caller left after %s", elapsed)
				}
				<-job.done
				c.transfers.wait.Wait()
			})
		})
	}
}

func checkFetchDeadlineOrder(t *testing.T, idle bool) {
	t.Helper()
	const repo = "origin/team/widget"
	c, p, lookups, limit := fetchDeadlineFixture(t, idle)
	started := make(chan struct{})
	at := c.config.Now()
	// Model only the held transport. Use the actual transfer lifetime, progress
	// watcher, error classification, durable failure record and caller wait paths.
	job := c.joinTransfer(p+"/fetch", nil, func(ctx context.Context, sending *atomic.Bool) outcome {
		ctx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		progress := watchProgress(cancel, c.budgets.idle)
		defer progress.close()
		progress.moved = sending
		w := commandWriter{Writer: io.Discard, progress: progress}
		_, _ = w.Write([]byte("Receiving objects: 1% (1/100)"))
		close(started)
		<-ctx.Done()
		failure := c.commandFailure(command{remote: &Remote{}}, &nativeDetail{}, context.Cause(ctx))
		return outcome{err: c.recordRefreshResult(p, failure)}
	}, func(context.Context, outcome, ending) {})
	<-started
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := c.refreshQuietly(ctx, repo, true)
	var updating *gitport.FetchUnfinishedError
	if !errors.As(err, &updating) || publicerr.Permanent(err) {
		t.Fatal("a fetch past its caller's wait was not reported as still updating", err)
	}
	if elapsed := c.config.Now().Sub(at); elapsed != 50*time.Millisecond {
		t.Fatal("caller did not leave at its wait", elapsed)
	}
	select {
	case <-job.done:
		t.Fatal("fetch ended before its caller left")
	default:
	}
	<-job.done
	c.transfers.wait.Wait()
	if elapsed := c.config.Now().Sub(at); elapsed != limit {
		t.Fatal("fetch ended at another bound", elapsed, limit)
	}
	if !errors.Is(job.result.err, context.DeadlineExceeded) {
		t.Fatal("fetch lost deadline cause", job.result.err)
	}
	if failed := readRefreshTime(filepath.Join(p, refreshFailureFile)); !failed.Equal(c.config.Now()) {
		t.Fatal("fetch failure was not recorded at its own deadline", failed)
	}
	_, err = c.refreshQuietly(t.Context(), repo, false)
	var outage *gitport.UnavailableError
	if !errors.As(err, &outage) || outage.Op != "forge" || lookups.Load() != 0 {
		t.Fatal("fetch failure was not recorded", err)
	}
}

func fetchDeadlineFixture(t *testing.T, idle bool) (*Cache, string, *atomic.Int32, time.Duration) {
	t.Helper()
	const repo = "origin/team/widget"
	lookups := new(atomic.Int32)
	c := &Cache{ctx: t.Context(), budgets: defaultGitBudgets(),
		transfers: &transfers{running: map[string]*transfer{}},
		config: Config{Root: t.TempDir(), Now: (clock.RealClock{}).Now,
			Upstream: func(context.Context, string) (Remote, error) {
				lookups.Add(1)
				return Remote{}, errors.New("unexpected forge lookup")
			}},
	}
	p, err := c.path(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	c.budgets.background = 300 * time.Millisecond
	limit := c.budgets.background
	if idle {
		limit = 200 * time.Millisecond
		c.budgets.idle = limit
	}
	return c, p, lookups, limit
}
