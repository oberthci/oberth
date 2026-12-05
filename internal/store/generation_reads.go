package store

import (
	"context"
	"sync"

	"golang.org/x/sync/singleflight"
)

// Only raw durable facts are retained. Authority and public projections remain
// per request. A committed generation discards the previous bounded working set.
// Overflow still shares overlapping reads without retaining their result.
type generationReads[T any] struct {
	mu         sync.Mutex
	inflight   singleflight.Group
	generation uint64
	entryLimit int // zero keeps the event/catalogue working-set limit
	bytes      int
	values     map[string]T
}

const generationReadEntries = 16
const generationReadBytes = 4 << 20

func (c *generationReads[T]) load(generation uint64, key string) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.values == nil || generation > c.generation {
		c.generation, c.bytes, c.values = generation, 0, make(map[string]T)
	}
	value, ok := c.values[key]
	return value, ok && generation == c.generation
}

func (c *generationReads[T]) retain(generation uint64, key string, value T, size int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	size += len(key)
	limit := c.entryLimit
	if limit == 0 {
		limit = generationReadEntries
	}
	if generation != c.generation || len(c.values) >= limit || size > generationReadBytes-c.bytes {
		return
	}
	if _, exists := c.values[key]; !exists {
		c.values[key], c.bytes = value, c.bytes+size
	}
}

func (cache *generationReads[T]) read(ctx context.Context, generation uint64, key string, read func(context.Context) (T, int, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if value, ok := cache.load(generation, key); ok {
		return value, nil
	}
	return sharedStoreRead(ctx, &cache.inflight, key, func(ctx context.Context) (T, error) {
		if value, ok := cache.load(generation, key); ok {
			return value, nil
		}
		value, size, err := read(ctx)
		if err == nil && ctx.Err() == nil {
			cache.retain(generation, key, value, size)
		}
		return value, err
	})
}
