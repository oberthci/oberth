package argowatch

import (
	"testing"
	"testing/synctest"
	"time"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
)

func TestNativeWatchClosurePreservesContinuity(t *testing.T) {
	for index, source := range []string{"workflow", "pod", "node"} {
		t.Run(source, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := &Hub{now: func() time.Time { return time.Unix(1800000000, 0) }, epochs: [3]uint64{1, 1, 1}}
				var observations []NativeObservation
				h.OnObservation(func(event NativeObservation) { observations = append(observations, event) })
				h.sourceHealth(index, true)
				underlying := watch.NewRaceFreeFake()
				wrapped := h.watch(t.Context(), index, underlying)
				underlying.Stop()
				if event, ok := <-wrapped.ResultChan(); ok {
					t.Fatalf("normal closure fabricated an event: %+v", event)
				}
				wrapped.Stop()
				synctest.Wait()
				if len(observations) != 1 || !h.healthy[index] || !h.synced[index] || h.epochs[index] != 1 {
					t.Fatalf("normal closure broke continuity: %+v", observations)
				}
			})
		})
	}
}

func TestNativeWatchErrorAndTombstoneAreOrdered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &Hub{now: func() time.Time { return time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC) }, epochs: [3]uint64{1, 1, 1}}
		var observations []NativeObservation
		h.OnObservation(func(event NativeObservation) { observations = append(observations, event) })
		underlying := watch.NewRaceFreeFake()
		wrapped := h.watch(t.Context(), 1, underlying)
		if h.healthy[1] {
			t.Fatal("watch-open restored continuity")
		}
		h.listed(1, &core.PodList{}, nil)
		pod := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "own", UID: "pod"}}
		underlying.Delete(pod)
		if event := <-wrapped.ResultChan(); event.Type != watch.Deleted {
			t.Fatal(event)
		}
		last := observations[len(observations)-1]
		if !last.Deleted || last.Object != pod || !last.Healthy {
			t.Fatal("cache delivery preceded tombstone", last)
		}
		status := &meta.Status{Status: meta.StatusFailure, Reason: meta.StatusReasonExpired, Code: 410}
		underlying.Error(status)
		if event := <-wrapped.ResultChan(); event.Type != watch.Error || event.Object != status {
			t.Fatal("watch error was not forwarded", event)
		}
		underlying.Stop()
		if _, ok := <-wrapped.ResultChan(); ok {
			t.Fatal("closed source stayed open")
		}
		synctest.Wait()
		broken := observations[len(observations)-1]
		assertWatchBreak(t, last, broken)
		wrapped.Stop()
		h.listed(1, &core.PodList{Items: []core.Pod{*pod}}, nil)
		reobserved := observations[len(observations)-1]
		if !reobserved.Healthy || reobserved.Object == nil || reobserved.Epoch != broken.Epoch {
			t.Fatal("identical relist did not reobserve new epoch", reobserved)
		}
	})
}

func assertWatchBreak(t *testing.T, last, broken NativeObservation) {
	t.Helper()
	if broken.Healthy || broken.Sequence <= last.Sequence || broken.Epoch <= last.Epoch {
		t.Fatal("watch error did not break continuity", broken)
	}
}
