package service

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/stateport"
)

// readGroup holds only simultaneous reads. Each consumer owns authorization,
// cancellation and its returned copy; no completed result remains in the map.
type readGroup[T any] struct {
	mu     sync.Mutex
	active map[string]*sharedFlight[T]
}

type sharedFlight[T any] struct {
	sub        stateport.Subscription
	generation uint64
	done       chan struct{}
	cancel     context.CancelFunc
	users      int
	value      T
	err        error
}

type sharedQuery[T any] struct {
	key     string
	scope   stateport.ChangeScope
	read    func(context.Context) (T, error)
	clone   func(T) T
	recheck func(context.Context) error
	// A captured event page keeps its upper cursor even if a later event commits.
	complete func(T) bool
}

func readKey(a actor.Actor, query any) string {
	// Both inputs contain only bounded, typed query values, never request bytes.
	value, _ := json.Marshal(struct {
		Actor actor.Actor
		Query any
	}{a, query})
	return string(value)
}

func sharedRead[T any](ctx context.Context, s *Service, group *readGroup[T], q sharedQuery[T]) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	f, err := group.join(s, q)
	if err != nil {
		return zero, err
	}
	defer group.leave(q.key, f)
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case <-f.done:
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		if s.ctx.Err() != nil {
			return zero, refuse(unavailable)
		}
		if f.err != nil {
			return zero, f.err
		}
		return q.clone(f.value), nil
	}
}

func (group *readGroup[T]) join(s *Service, q sharedQuery[T]) (*sharedFlight[T], error) {
	group.mu.Lock()
	defer group.mu.Unlock()
	if group.active == nil {
		group.active = make(map[string]*sharedFlight[T])
	}
	f := group.active[q.key]
	if f == nil || f.generation != f.sub.Generation() {
		s.mu.Lock()
		if s.closing {
			s.mu.Unlock()
			return nil, refuse(unavailable)
		}
		s.tasks.Add(1)
		s.mu.Unlock()
		read, cancel := context.WithTimeout(s.ctx, readTimeout)
		f = &sharedFlight[T]{done: make(chan struct{}), cancel: cancel}
		group.active[q.key] = f
		// Register under the same lock that admits joiners, before any durable read.
		f.sub = s.c.Events.Subscribe(q.scope)
		f.generation = f.sub.Generation()
		go func() { defer s.tasks.Done(); group.run(read, q, f) }()
	}
	f.users++
	return f, nil
}

func (g *readGroup[T]) run(ctx context.Context, q sharedQuery[T], f *sharedFlight[T]) {
	defer f.cancel()
	defer f.sub.Close()
	for {
		generation := f.sub.Generation()
		value, err := q.read(ctx)
		g.mu.Lock()
		if err == nil {
			err = ctx.Err()
		}
		if err == nil && !q.complete(value) && generation != f.sub.Generation() {
			g.mu.Unlock()
			if q.recheck != nil {
				err = q.recheck(ctx)
			}
			if err == nil {
				continue
			}
			g.mu.Lock()
		}
		if g.active[q.key] == f {
			delete(g.active, q.key)
		}
		f.value, f.err = value, err
		close(f.done)
		g.mu.Unlock()
		return
	}
}

func (g *readGroup[T]) leave(key string, f *sharedFlight[T]) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f.users--
	if f.users == 0 {
		if g.active[key] == f {
			delete(g.active, key)
		}
		f.cancel()
	}
}
