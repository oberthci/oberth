package gitcache

import (
	"context"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"k8s.io/utils/clock"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
)

// backgroundBound is how long a forge transfer that outlives its callers (a
// first clone, a refresh fetch) may run. It is separate from the caller's
// deadline (a request or a schedule sync allows seconds): thirty minutes
// carries a few gigabytes over a modest link, and the idle budget still ends
// a transfer whose data stops moving.
const backgroundBound = 30 * time.Minute

// outcome is a transfer's result: the public refs it moved, the forge head it
// read, and its error.
type outcome struct {
	updates []RefUpdate
	head    gitport.Ref
	proof   evidence
	cached  bool
	err     error
}

// transfer is one forge transfer running under the cache lifetime; done
// closes when result is final.
type transfer struct {
	done   chan struct{}
	result outcome
	// waiting counts the callers still waiting for the result; left records
	// that a caller stopped waiting before the transfer ended.
	waiting int
	joiners uint64
	left    bool
	// unanswered records that a caller waited its whole head wait for this
	// read in vain, with its own context still live.
	unanswered bool
	// sending records that the forge began sending the transfer a pack, so a
	// caller that stops waiting can tell a transfer under way from a forge
	// that stalls with an error or nothing. run receives it for its forge
	// command.
	sending atomic.Bool
}

// ending is what a transfer knows about its callers when its result is final:
// whether one left, and whether none waits to take the result.
type ending struct{ left, unattended bool }

// transfers holds the transfers still running, at most one per key, and lets
// Close wait for them.
type transfers struct {
	mu      sync.Mutex
	running map[string]*transfer
	closed  bool
	wait    sync.WaitGroup
}

// close refuses every later transfer, then waits for the ones that started: a
// transfer starts under mu only while closed is false, so none starts once
// Wait has begun.
func (f *transfers) close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	f.wait.Wait()
}

// joinTransfer counts the caller in on the transfer running under key, or
// starts run under the cache lifetime and the background bound. ended runs
// once the result is final, with what the transfer then knew of its callers.
// The starter's promotion owner, if any, owns the failure's one log line,
// whichever caller joins: the run carries it and claims the line before any
// caller reads the result. Superseded evidence is not yet a failure, because
// its caller may read again; a caller that gives up logs it.
func (c *Cache) joinTransfer(key string, owner *gitport.PromotionFailure, run func(context.Context, *atomic.Bool) outcome, ended func(context.Context, outcome, ending)) *transfer {
	c.transfers.mu.Lock()
	defer c.transfers.mu.Unlock()
	if t := c.transfers.running[key]; t != nil {
		t.waiting++
		t.joiners++
		return t
	}
	t := &transfer{done: make(chan struct{}), waiting: 1}
	if c.transfers.closed || c.ctx.Err() != nil {
		t.result.err = unavailable("cache", context.Canceled)
		close(t.done)
		return t
	}
	c.transfers.running[key] = t
	c.transfers.wait.Go(func() {
		ctx, cancel := context.WithTimeout(c.ctx, c.budgets.background)
		defer cancel()
		if owner != nil {
			ctx = gitport.WithPromotionFailure(ctx, *owner)
		}
		ctx, observation := sourcedelivery.Observe(ctx, "job")
		endService := sourcedelivery.Measure(ctx, transferPhase(key), false)
		result := run(ctx, &t.sending)
		endService()
		var outage *gitport.UnavailableError
		if errors.As(result.err, &outage) && !errors.Is(result.err, errEvidenceSuperseded) {
			owner.Log(outage)
		}
		summary := finishObservation(observation, result.err)
		summary.Leaders = 1
		if !summary.Blocked {
			summary.Phase = transferPhase(key)
		}
		c.transfers.mu.Lock()
		delete(c.transfers.running, key)
		summary.Joiners = t.joiners
		end := ending{left: t.left, unattended: t.waiting == 0}
		t.result = result
		c.transfers.mu.Unlock()
		if c.config.Observe != nil {
			c.config.Observe(summary)
		}
		close(t.done)
		ended(ctx, result, end)
	})
	return t
}

// awaitTransfer waits within ctx for t under key. It reports false when ctx
// ended while the transfer still runs: the caller has then left it. Otherwise
// the caller takes the result, and the moved refs go to the first taker only.
func (c *Cache) awaitTransfer(ctx context.Context, key string, t *transfer) (outcome, bool) {
	select {
	case <-t.done:
	default:
		defer sourcedelivery.Measure(ctx, transferPhase(key), true)()
		if c.config.Log != nil {
			started := (clock.RealClock{}).Now()
			defer func() {
				c.config.Log(reasonForgeWait, fmt.Sprintf("%s_wait=%s", transferPhase(key), (clock.RealClock{}).Since(started)))
			}()
		}
		select {
		case <-t.done:
		case <-ctx.Done():
			if c.leave(key, t) {
				return outcome{}, false
			}
			<-t.done
		}
	}
	c.transfers.mu.Lock()
	defer c.transfers.mu.Unlock()
	result := t.result
	t.result.updates = nil
	return result, true
}

// unansweredRead reports whether a caller already waited its whole head wait
// for t in vain.
func (c *Cache) unansweredRead(t *transfer) bool {
	c.transfers.mu.Lock()
	defer c.transfers.mu.Unlock()
	return t.unanswered
}

// markUnanswered records that a caller waited its whole head wait for t.
func (c *Cache) markUnanswered(t *transfer) {
	c.transfers.mu.Lock()
	defer c.transfers.mu.Unlock()
	t.unanswered = true
}

// leave marks that a caller stopped waiting while the transfer still runs. It
// reports false when the transfer had already ended: the caller then takes
// its result like any waiter, and no outcome falls between "continues" and
// what the transfer does when it ends unattended.
func (c *Cache) leave(key string, t *transfer) bool {
	c.transfers.mu.Lock()
	defer c.transfers.mu.Unlock()
	if c.transfers.running[key] != t {
		return false
	}
	t.left = true
	t.waiting--
	return true
}

func transferPhase(key string) sourcedelivery.Phase {
	op, _, _ := strings.Cut(key, "\x00")
	switch {
	case strings.HasSuffix(op, "/object"):
		return sourcedelivery.Object
	case strings.HasSuffix(op, "/fetch"), strings.HasSuffix(op, ".git"):
		return sourcedelivery.Refresh
	default:
		return sourcedelivery.Head
	}
}
