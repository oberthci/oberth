package gitcache

import (
	"strings"
	"time"
)

// SetBackgroundBound replaces backgroundBound for one cache.
func SetBackgroundBound(c *Cache, d time.Duration) { c.budgets.background = d }

// SetRefreshWait replaces the forge wait, the wait of a refresh's caller,
// for one cache.
func SetRefreshWait(c *Cache, d time.Duration) { c.budgets.refreshWait = d }

// SetHeadWait replaces the cached head wait, an eligible pin's short wait
// for the forge's default head, for one cache, and returns a function that restores it between readers.
func SetHeadWait(c *Cache, d time.Duration) func() {
	before := c.budgets.headWait
	c.budgets.headWait = d
	return func() { c.budgets.headWait = before }
}

// CacheTrustWindow and the forge refusal reasons, for tests.
const (
	CacheTrustWindow      = cacheTrustWindow
	ReasonForgeWait       = reasonForgeWait
	ReasonForgeSilent     = reasonForgeSilent
	RemedyForgeSilent     = remedyForgeSilent
	ReasonEvidenceChanged = reasonEvidenceChanged
	RemedyEvidenceChanged = remedyEvidenceChanged
	ReasonForgeRefused    = reasonForgeRefused
	ReasonForgeFailed     = reasonForgeFailed
	RemedyForgeFailed     = remedyForgeFailed
)

// WaitBackground waits for running first clones and refresh fetches,
// including what each does after it ends, without ending the cache's
// lifetime.
func WaitBackground(c *Cache) { c.transfers.wait.Wait() }

// FetchWaiterReady observes a joined caller after the native pipe reader
// consumed pack progress. Progress alone may precede a later caller joining.
func FetchWaiterReady(c *Cache, repo string) bool {
	p, err := c.path(repo)
	if err != nil {
		return false
	}
	c.transfers.mu.Lock()
	defer c.transfers.mu.Unlock()
	fetch := c.transfers.running[p+"/fetch"]
	return fetch != nil && fetch.waiting > 0 && fetch.sending.Load()
}

// HeadWaiters counts callers still awaiting an admission head exchange.
func HeadWaiters(c *Cache, repo string) int {
	p, _ := c.path(repo)
	c.transfers.mu.Lock()
	defer c.transfers.mu.Unlock()
	waiting := 0
	for key, job := range c.transfers.running {
		if strings.HasPrefix(key, p+"/admission-head\x00") {
			waiting += job.waiting
		}
	}
	return waiting
}

// CloneHasWaiter reports whether an Init caller has joined the first clone.
func CloneHasWaiter(c *Cache, repo string) bool {
	p, err := c.path(repo)
	if err != nil {
		return false
	}
	c.transfers.mu.Lock()
	defer c.transfers.mu.Unlock()
	clone := c.transfers.running[p]
	return clone != nil && clone.waiting > 0
}
