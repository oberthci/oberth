package service

import (
	"fmt"
	"testing"
	"time"
)

func TestNextCacheBoundAndGateCleanup(t *testing.T) {
	now := time.Unix(2000000000, 0)
	s := &Service{c: Config{Now: func() time.Time { return now }}, gates: map[string]*gate{}}
	cache := nextCache[int]{}
	fillNextCachePastCapacity(t, s, &cache)

	reads := 0
	load := func() int { reads++; return reads }
	for range 2 {
		got, err := cache.load(t.Context(), s, "expiry", load)
		if err != nil || got != 1 || reads != 1 {
			t.Fatalf("unexpired load: value=%d reads=%d err=%v", got, reads, err)
		}
	}
	now = now.Add(6 * time.Second)
	got, err := cache.load(t.Context(), s, "expiry", load)
	if err != nil || got != 2 || reads != 2 || len(cache.values) != 1 {
		t.Fatalf("expired load: value=%d reads=%d entries=%d err=%v", got, reads, len(cache.values), err)
	}
	_, err = cache.load(t.Context(), s, "fresh", func() int { return 301 })
	if err != nil || len(cache.values) != 2 {
		t.Fatalf("post-expiry load: entries=%d err=%v", len(cache.values), err)
	}
}

func fillNextCachePastCapacity(t *testing.T, s *Service, cache *nextCache[int]) {
	t.Helper()
	for i := range 300 {
		got, err := cache.load(t.Context(), s, fmt.Sprintf("repo:%d", i), func() int { return i })
		if err != nil || got != i {
			t.Fatalf("load: %d %v", got, err)
		}
		if len(cache.values) > 256 {
			t.Fatalf("resident cache=%d exceeds limit=256", len(cache.values))
		}
		if len(s.gates) != 0 {
			t.Fatalf("completed load retained gates: %d", len(s.gates))
		}
	}
}
