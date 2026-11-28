package gitcache

import (
	"time"
)

// EvidenceBarrier pauses completed upstream snapshots or ancestry checks.
func EvidenceBarrier(c *Cache, barrier func(string)) { c.evidenceReady = barrier }

// EvidenceTimes exposes proof ages and ordering without renewing either proof.
func EvidenceTimes(c *Cache, repo string) (time.Time, time.Time, uint64, uint64) {
	p, _ := c.path(repo)
	c.answers.mu.Lock()
	defer c.answers.mu.Unlock()
	s := c.answers.stores[p]
	return s.answer.proof.at, s.snapshot.proof.at, s.generation, s.serial
}
