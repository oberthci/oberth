package gitcache

import "time"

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
