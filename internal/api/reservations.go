package api

import "sync"

type reservations struct {
	mu     sync.Mutex
	counts map[string]int
}
