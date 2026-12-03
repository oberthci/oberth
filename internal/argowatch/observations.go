package argowatch

import (
	"context"
	"sync"
	"time"

	apimeta "k8s.io/apimachinery/pkg/api/meta"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
)

// NativeObservation is ordered before cache delivery, including deletions and
// source failures. The callback must compact synchronously, without I/O, and
// must not retain Object or call back into the Hub.
type NativeObservation struct {
	Source                   string
	Epoch, Sequence          uint64
	At                       time.Time
	Healthy, Synced, Deleted bool
	Object                   runtime.Object
}

func (h *Hub) OnObservation(fn func(NativeObservation)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.observed = fn
}

func (h *Hub) observation(index int, object runtime.Object, deleted bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.emitLocked(index, object, deleted)
}

func (h *Hub) emitLocked(index int, object runtime.Object, deleted bool) {
	h.sequence++
	if h.observed != nil {
		h.observed(NativeObservation{Source: []string{"workflow", "pod", "node"}[index], Epoch: h.epochs[index], Sequence: h.sequence, At: h.now().UTC(), Healthy: h.healthy[index], Synced: h.synced[index], Deleted: deleted, Object: object})
	}
}

func (h *Hub) sourceHealth(index int, healthy bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.healthy[index] == healthy && (!healthy || h.synced[index]) {
		return
	}
	if !healthy {
		h.epochs[index]++
		h.synced[index] = false
	} else {
		h.synced[index] = true
	}
	h.healthy[index] = healthy
	h.emitLocked(index, nil, false)
}

func (h *Hub) listed(index int, object runtime.Object, err error) {
	if err != nil {
		h.sourceHealth(index, false)
		return
	}
	h.sourceHealth(index, true)
	// Even an identical relist reobserves objects in the newly synchronized epoch.
	_ = apimeta.EachListItem(object, func(item runtime.Object) error {
		h.observation(index, item, false)
		return nil
	})
}

type orderedWatch struct {
	watch.Interface
	once   sync.Once
	stop   chan struct{}
	result chan watch.Event
	done   chan struct{}
}

func (w *orderedWatch) Stop() {
	w.once.Do(func() { close(w.stop); w.Interface.Stop() })
	<-w.done
}
func (w *orderedWatch) ResultChan() <-chan watch.Event { return w.result }

func (h *Hub) watch(ctx context.Context, index int, native watch.Interface) watch.Interface {
	w := &orderedWatch{Interface: native, stop: make(chan struct{}), result: make(chan watch.Event), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		defer close(w.result)
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.stop:
				return
			case event, ok := <-native.ResultChan():
				if !ok {
					h.requireRelist(ctx, index, w)
					return
				}
				h.watchEvent(index, event)
				select {
				case w.result <- event:
				case <-ctx.Done():
					return
				case <-w.stop:
					return
				}
				if event.Type == watch.Error {
					return
				}
			}
		}
	}()
	return w
}

// A resumed watch cannot reobserve unchanged or deleted objects after a failure.
// Ask the existing reflector to relist before restoring coverage.
func (h *Hub) requireRelist(ctx context.Context, index int, w *orderedWatch) {
	h.mu.RLock()
	healthy := h.healthy[index]
	h.mu.RUnlock()
	if healthy {
		return
	}
	select {
	case w.result <- watch.Event{Type: watch.Error, Object: &meta.Status{Status: meta.StatusFailure, Reason: meta.StatusReasonExpired, Code: 410, Message: "Watch closed; synchronized re-observation required."}}:
	case <-ctx.Done():
	case <-w.stop:
	}
}

func (h *Hub) watchEvent(index int, event watch.Event) {
	switch event.Type {
	case watch.Error:
		h.sourceHealth(index, false)
	case watch.Bookmark:
		if object, ok := event.Object.(meta.Object); ok && object.GetAnnotations()["k8s.io/initial-events-end"] == "true" {
			h.sourceHealth(index, true)
		}
	case watch.Added, watch.Modified, watch.Deleted:
		h.observation(index, event.Object, event.Type == watch.Deleted)
	}
}
