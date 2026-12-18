package argojob

import (
	"context"
	"errors"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
)

func newTestExecutor(t testing.TB, c Config) *Executor {
	t.Helper()
	e := New(c)
	t.Cleanup(e.Shutdown)
	return e
}

func newTestQueueExecutor(t *testing.T, c Config) *Executor {
	t.Helper()
	e := newExecutor(c)
	t.Cleanup(e.queue.ShutDown)
	return e
}

var synctestBubble = regexp.MustCompile(`^goroutine \d+ \[[^\n]*, synctest bubble (\d+)[\] ]`)

// bubbleGoroutines counts the live goroutines of the caller's synctest bubble.
// runtime.NumGoroutine counts the whole process: finalizers and the helpers or
// executors of other tests start and end at any time and are not this executor's (#2599).
func bubbleGoroutines(t *testing.T) int {
	t.Helper()
	own := synctestBubble.FindStringSubmatch(goroutineStacks(false))
	if own == nil {
		t.Fatal("caller is not in a synctest bubble")
	}
	count := 0
	for _, g := range strings.Split(goroutineStacks(true), "\n\n") {
		if m := synctestBubble.FindStringSubmatch(g); m != nil && m[1] == own[1] {
			count++
		}
	}
	return count
}

func goroutineStacks(all bool) string {
	buf := make([]byte, 1<<16)
	for {
		n := runtime.Stack(buf, all)
		if n < len(buf) {
			return string(buf[:n])
		}
		buf = make([]byte, 2*len(buf))
	}
}

func TestExecutorCleanupReleasesQueueGoroutines(t *testing.T) {
	for _, mode := range []string{"unused", "ran"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				before := bubbleGoroutines(t)
				var e *Executor
				t.Cleanup(func() {
					synctest.Wait()
					if got := bubbleGoroutines(t); got != before {
						e.queue.ShutDown()
						e.collector.queue.ShutDown()
						synctest.Wait()
						t.Errorf("executor cleanup left %d queue goroutines", got-before)
					}
				})
				e = newTestExecutor(t, Config{})
				synctest.Wait()
				if got := bubbleGoroutines(t) - before; got != 2 {
					t.Fatalf("constructor queue goroutines = %d, want 2", got)
				}
				if mode == "ran" {
					ctx, cancel := context.WithCancel(t.Context())
					cancel()
					if err := e.Run(ctx); !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
				}
			})
		})
	}
}
