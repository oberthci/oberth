package argojob

import (
	"context"
	"errors"
	"runtime"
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

func TestExecutorCleanupReleasesQueueGoroutines(t *testing.T) {
	for _, mode := range []string{"unused", "ran"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				before := runtime.NumGoroutine()
				var e *Executor
				t.Cleanup(func() {
					synctest.Wait()
					if got := runtime.NumGoroutine(); got != before {
						e.queue.ShutDown()
						e.collector.queue.ShutDown()
						synctest.Wait()
						t.Errorf("executor cleanup left %d queue goroutines", got-before)
					}
				})
				e = newTestExecutor(t, Config{})
				synctest.Wait()
				if got := runtime.NumGoroutine() - before; got != 2 {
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
