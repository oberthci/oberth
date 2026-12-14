package api

import (
	"context"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

type taskGetWait struct {
	mu      sync.Mutex
	server  *Server
	cancel  context.CancelFunc
	waiting bool
}

func (s *Server) taskReadContext(ctx context.Context, method string) (context.Context, context.CancelFunc) {
	if method != "tasks/get" {
		return s.taskRequestContext(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	wait := &taskGetWait{server: s, cancel: cancel}
	stop := context.AfterFunc(s.observers, wait.drain)
	return apicontract.WithTaskWaiter(ctx, wait.wait), func() { stop(); cancel() }
}

func (w *taskGetWait) drain() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.waiting {
		w.cancel()
	}
}

func (w *taskGetWait) wait(ctx context.Context, changed, stopped <-chan struct{}) bool {
	w.mu.Lock()
	if w.server.draining.Load() {
		w.cancel()
		w.mu.Unlock()
		return false
	}
	w.waiting = true
	w.mu.Unlock()
	ready := false
	select {
	case <-changed:
		ready = true
	case <-w.server.drain:
	case <-stopped:
	case <-ctx.Done():
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.server.draining.Load() {
		return false
	}
	w.waiting = false
	return ready && ctx.Err() == nil
}
