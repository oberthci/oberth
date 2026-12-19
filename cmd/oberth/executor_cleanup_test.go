package main

import (
	wffake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	"io"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/clock"
	"regexp"
	"runtime"
	"strings"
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

var synctestBubble = regexp.MustCompile(`^goroutine \d+ \[[^\n]*, synctest bubble (\d+)[\] ]`)

// bubbleGoroutines counts the live goroutines of the caller's synctest bubble.
// runtime.NumGoroutine counts the whole process: finalizers and the helpers or
// executors of other tests start and end at any time and are not this part's (#2603).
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

func TestNativePartCloseReleasesUnstartedExecutor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &composition{identity: &serverIdentity{}, clock: serverClock{Now: clock.RealClock{}.Now}, health: &health{}, diagnostic: io.Discard}
		o := &serverOwners{c: c, cluster: clusterClients{Kube: kubefake.NewClientset(), Argo: wffake.NewSimpleClientset()}}
		before := bubbleGoroutines(t)
		part, err := o.nativePart(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(o.native.Shutdown)
		synctest.Wait()
		if got := bubbleGoroutines(t) - before; got != 2 {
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
		if got := bubbleGoroutines(t); got != before {
			t.Errorf("unstarted native part left %d queue goroutines", got-before)
		}
		if !o.sources.closed {
			t.Error("native part left source sessions open")
		}
	})
}
