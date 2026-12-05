package client

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

// Pacing holds no result or authority cache. Every forwarded read still checks
// live server authority. Per-handle gates keep concurrent host reads from bursting;
// other handles, tools and cancellation remain independent.
type taskPolls struct {
	mu      sync.Mutex
	entries map[string]*taskPoll
}
type taskPoll struct {
	gate  chan struct{}
	next  time.Time
	delay time.Duration
	users int
}

func (p *taskPolls) acquire(id string, now time.Time) (*taskPoll, func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries == nil {
		p.entries = map[string]*taskPoll{}
	}
	for key, entry := range p.entries {
		// Idle pacing metadata is disposable; never retain completed result bytes.
		if entry.users == 0 && now.Sub(entry.next) > time.Minute {
			delete(p.entries, key)
		}
	}
	entry := p.entries[id]
	if entry == nil {
		// At most 64 host requests can be active. Bound idle metadata too.
		if len(p.entries) >= 1024 {
			for key, candidate := range p.entries {
				if candidate.users == 0 {
					delete(p.entries, key)
					break
				}
			}
		}
		entry = &taskPoll{gate: make(chan struct{}, 1)}
		p.entries[id] = entry
	}
	entry.users++
	return entry, func() {
		p.mu.Lock()
		entry.users--
		p.mu.Unlock()
	}
}

func (b *bridge) pollTask(ctx context.Context, req rpcRequest) {
	id, _ := req.RoutingName()
	entry, release := b.polls.acquire(id, b.client.now())
	defer release()
	select {
	case entry.gate <- struct{}{}:
		defer func() { <-entry.gate }()
	case <-ctx.Done():
		return
	}
	if delay := entry.next.Sub(b.client.now()); delay > 0 {
		if b.client.wait(ctx, delay) != nil {
			return
		}
	}
	data, err := b.direct(ctx, req)
	data, err = b.checkProtocol(req, data, err)
	if err != nil {
		if ctx.Err() == nil {
			b.rpcError(req.ID, -32000, err)
		}
		return
	}
	var reply struct{ Result apicontract.Task }
	if json.Unmarshal(data, &reply) == nil && reply.Result.TaskID == id {
		b.polls.advance(entry, reply.Result, b.client.now())
	}
	_ = b.emit(ctx, b.displayTask(req, data))
}

func (p *taskPolls) advance(entry *taskPoll, task apicontract.Task, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch task.Status {
	case "completed", "failed", "cancelled":
		// No background reader is started. Explicit later reads still go upstream
		// so revocation, retention and server restart cannot be bypassed.
		entry.next, entry.delay = time.Time{}, 0
	default:
		switch entry.delay {
		case 0:
			entry.delay = time.Second
		case time.Second:
			entry.delay = 2 * time.Second
		case 2 * time.Second:
			entry.delay = 5 * time.Second
		case 5 * time.Second:
			entry.delay = 15 * time.Second
		default:
			entry.delay = 30 * time.Second
		}
		advertised := time.Duration(task.PollIntervalMS) * time.Millisecond
		entry.next = now.Add(max(entry.delay, advertised))
	}
}

func (b *bridge) paceCreatedTask(ctx context.Context, data []byte) {
	var reply struct{ Result apicontract.Task }
	if json.Unmarshal(data, &reply) != nil || reply.Result.TaskID == "" {
		return
	}
	entry, release := b.polls.acquire(reply.Result.TaskID, b.client.now())
	defer release()
	select {
	case entry.gate <- struct{}{}:
		defer func() { <-entry.gate }()
		b.polls.advance(entry, reply.Result, b.client.now())
	case <-ctx.Done():
	}
}
