package main

import (
	wffake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	"io"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/clock"
	"runtime"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/argojob"
)

func newTestExecutor(t testing.TB, c argojob.Config) *argojob.Executor {
	t.Helper()
	e := argojob.New(c)
	t.Cleanup(e.Shutdown)
	return e
}

func TestNativePartCloseReleasesUnstartedExecutor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &composition{identity: &serverIdentity{}, clock: serverClock{Now: clock.RealClock{}.Now}, health: &health{}, diagnostic: io.Discard}
		o := &serverOwners{c: c, cluster: clusterClients{Kube: kubefake.NewClientset(), Argo: wffake.NewSimpleClientset()}}
		before := runtime.NumGoroutine()
		part, err := o.nativePart(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(o.native.Shutdown)
		synctest.Wait()
		if got := runtime.NumGoroutine() - before; got != 2 {
			t.Fatalf("constructor queue goroutines = %d, want 2", got)
		}
		life := newLifecycle(t.Context(), []Part{part})
		if err := life.stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := life.stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := runtime.NumGoroutine(); got != before {
			t.Errorf("unstarted native part left %d queue goroutines", got-before)
		}
		if !o.sources.closed {
			t.Error("native part left source sessions open")
		}
	})
}
