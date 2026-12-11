package service

import (
	"context"
	"time"
)

const nextCacheTTL = 5 * time.Second
const nextCacheLimit = 256

type nextCached[T any] struct {
	value T
	until time.Time
}

// Only advisory facts are retained. Current caller authority and all explicit
// actions still consult their own policy; errors also expire after a short TTL.
// Service.mu protects the map, while a per-key gate coalesces concurrent polls.
type nextCache[T any] struct{ values map[string]nextCached[T] }

func (cache *nextCache[T]) load(ctx context.Context, s *Service, key string, read func() T) (T, error) {
	var zero T
	release, err := s.acquire(ctx, key)
	if err != nil {
		return zero, err
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	s.mu.Lock()
	now := s.c.Now()
	entry, ok := cache.values[key]
	s.mu.Unlock()
	if ok && now.Before(entry.until) {
		return entry.value, nil
	}
	value := read()
	s.mu.Lock()
	defer s.mu.Unlock()
	if cache.values == nil {
		cache.values = make(map[string]nextCached[T])
	}
	now = s.c.Now()
	for k, v := range cache.values {
		if !now.Before(v.until) || len(cache.values) >= nextCacheLimit {
			delete(cache.values, k)
		}
	}
	cache.values[key] = nextCached[T]{value, now.Add(nextCacheTTL)}
	return value, nil
}
