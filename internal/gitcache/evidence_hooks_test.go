package gitcache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// EvidenceBarrier pauses completed upstream snapshots or ancestry checks.
func EvidenceBarrier(c *Cache, barrier func(string)) { c.evidenceReady = barrier }

// HoldSlowHead supplies an in-flight head read whose caller can observe the
// forge timeout on demand while its own context is still live.
func HoldSlowHead(t *testing.T, c *Cache, repo string) func() {
	t.Helper()
	r, err := c.producer(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.path(repo)
	if err != nil {
		t.Fatal(err)
	}
	key := forgeJobKey(p, "admission-head", r, "")
	expired := make(chan struct{})
	job := c.joinTransfer(key, nil, func(context.Context, *atomic.Bool) outcome {
		<-expired
		return outcome{err: unavailable("forge", context.DeadlineExceeded)}
	}, noEnd)
	c.leave(key, job)
	expire := sync.OnceFunc(func() { close(expired) })
	t.Cleanup(expire)
	return expire
}

// EvidenceTimes exposes proof ages and ordering without renewing either proof.
func EvidenceTimes(c *Cache, repo string) (time.Time, time.Time, uint64, uint64) {
	p, _ := c.path(repo)
	c.answers.mu.Lock()
	defer c.answers.mu.Unlock()
	s := c.answers.stores[p]
	return s.answer.proof.at, s.snapshot.proof.at, s.generation, s.serial
}

// SupersedeEvidence ends every outstanding proof of repo, as a structural
// change of its store does.
func SupersedeEvidence(c *Cache, repo string) {
	p, _ := c.path(repo)
	c.forgetEvidence(p)
}
