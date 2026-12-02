package gitcache

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
)

// headAnswers orders observations and structural barriers per store. The
// repository gate precedes mu when both are needed. mu never spans upstream
// I/O or ancestry.
type headAnswers struct {
	mu            sync.Mutex
	stores        map[string]*headState
	registrations map[string]registrationState
}

type headState struct {
	identity           evidenceIdentity
	generation, serial uint64
	answer, snapshot   outcome
}

// evidence travels with direct results as well as retained proofs. Compatible
// observations advance serial without invalidating a consumer's generation.
type evidence struct {
	store              string
	identity           evidenceIdentity
	generation, serial uint64
	at                 time.Time
}

type evidenceIdentity struct {
	url, branch, fingerprint string
	repository               int64
}

func proofIdentity(r Remote) evidenceIdentity {
	return evidenceIdentity{url: r.URL, branch: r.DefaultBranch, repository: r.RepositoryID, fingerprint: r.IdentityFingerprint}
}

func newHeadAnswers() *headAnswers {
	return &headAnswers{stores: make(map[string]*headState), registrations: make(map[string]registrationState)}
}

func (s *headState) token(p string) evidence {
	return evidence{store: p, identity: s.identity, generation: s.generation, serial: s.serial}
}

func (s *headState) matches(e evidence) bool {
	return e.store != "" && s.identity == e.identity && s.generation == e.generation
}

func (s *headState) invalidate() {
	s.generation++
	s.answer, s.snapshot = outcome{}, outcome{}
}

func sameHead(a, b gitport.Ref) bool {
	return a.ObjectSHA != "" && a.ObjectSHA == a.CommitSHA && a == b
}

func (s *headState) currentHead() gitport.Ref {
	if s.answer.proof.store != "" {
		return s.answer.head
	}
	return s.snapshot.head
}

func recentEvidence(e evidence, now time.Time) bool {
	age := now.Sub(e.at)
	return !e.at.IsZero() && age >= 0 && age <= cacheTrustWindow
}

func (s *headState) usable(result outcome, now time.Time) bool {
	return s.matches(result.proof) && (result.err != nil || sameHead(s.currentHead(), result.head) && recentEvidence(result.proof, now))
}

func (s *headState) current(now time.Time) outcome {
	result := s.snapshot
	if s.answer.proof.store != "" && (s.answer.err != nil || recentEvidence(s.answer.proof, now)) {
		result = s.answer
	}
	if !s.usable(result, now) {
		return outcome{}
	}
	return result
}

// RegistrationChange serializes the existing registration mutation/receipt
// with evidence comparison. Its callback does local registration work only.
// Invalidating even an unsuccessful mutation also fences uncertain outcomes.
func (c *Cache) RegistrationChange(ctx context.Context, scope string, change func() error) error {
	c.registrationBoundary(scope, true)
	defer c.registrationBoundary(scope, false)
	paths, err := c.registrationPaths(scope)
	if err != nil {
		return err
	}
	var held []string
	defer func() {
		for i := len(held); i > 0; i-- {
			c.unlock(held[i-1])
		}
	}()
	for _, p := range paths {
		if err := c.lock(ctx, p); err != nil {
			return err
		}
		held = append(held, p)
	}
	c.answers.mu.Lock()
	for _, p := range paths {
		s := c.answers.stores[p]
		if s == nil {
			s = &headState{}
			c.answers.stores[p] = s
		}
		s.invalidate()
	}
	c.answers.mu.Unlock()
	for _, p := range paths {
		if err := writeDurable(filepath.Join(p, "oberth-refreshed"), nil); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return change()
}

func (c *Cache) registrationPaths(scope string) ([]string, error) {
	paths, err := c.repositories()
	if err != nil {
		return nil, err
	}
	c.answers.mu.Lock()
	for p := range c.answers.stores {
		paths = append(paths, p)
	}
	c.answers.mu.Unlock()
	slices.Sort(paths)
	paths = slices.Compact(paths)
	prefix := filepath.Join(c.config.Root, scope)
	selected := paths[:0]
	for _, p := range paths {
		if scope == "" || p == prefix+".git" || strings.HasPrefix(p, prefix+string(filepath.Separator)) {
			selected = append(selected, p)
		}
	}
	return selected, nil
}

// evidenceState is called with the repository gate and mu held. A tracking
// snapshot supplies equality even when expired, but never invents freshness.
func (c *Cache) evidenceState(ctx context.Context, p string, r Remote) *headState {
	identity := proofIdentity(r)
	s := c.answers.stores[p]
	if s != nil && s.identity == identity {
		return s
	}
	if s == nil {
		s = &headState{}
		c.answers.stores[p] = s
	}
	s.invalidate()
	s.identity = identity
	if refreshedFrom(p) == forgeIdentity(r) {
		if head, err := c.trackedHead(ctx, p, r.DefaultBranch); err == nil {
			proof := s.token(p)
			proof.at = c.lastRefresh(p)
			s.snapshot = outcome{head: head, proof: proof, cached: true}
		}
	}
	return s
}

func (c *Cache) beginEvidence(ctx context.Context, p string, r Remote) (evidence, error) {
	if err := c.lock(ctx, p); err != nil {
		return evidence{}, err
	}
	defer c.unlock(p)
	c.answers.mu.Lock()
	defer c.answers.mu.Unlock()
	// The captured lookup already supplied the endpoint. Scope receipts fence
	// it here; transfers recheck physical identity before importing their data.
	if !c.registrationMatches(r) {
		return evidence{}, superseded()
	}
	return c.evidenceState(ctx, p, r).token(p), nil
}

// recordHead preserves an obsolete token on a late result: its live consumer
// must reject it independently of whether the answer was retained.
func (c *Cache) recordHead(ctx context.Context, r Remote, result outcome) outcome {
	if err := ctx.Err(); err != nil {
		result.err = unavailable("cache", context.Cause(ctx))
		return result
	}
	p := result.proof.store
	if err := c.lock(ctx, p); err != nil {
		result.err = err
		return result
	}
	defer c.unlock(p)
	c.answers.mu.Lock()
	defer c.answers.mu.Unlock()
	s := c.answers.stores[p]
	if s == nil || !s.matches(result.proof) || c.matchRegistration(ctx, r) != nil || forgeSlow(result.err) {
		return result
	}
	if result.err != nil || !sameHead(s.currentHead(), result.head) {
		s.invalidate()
		if err := c.invalidateTracking(p); err != nil {
			result.err = unavailable("invalidate tracking evidence", err)
			result.head = gitport.Ref{}
			result.proof = s.token(p)
			s.answer = result
			return result
		}
	}
	if result.err == nil {
		s.serial++
	}
	at := result.proof.at
	result.proof = s.token(p)
	result.proof.at = at
	s.answer = result
	return result
}

func (c *Cache) invalidateTracking(p string) error {
	at, _ := readRecord(filepath.Join(p, "oberth-refreshed"))
	if err := writeDurable(filepath.Join(p, "oberth-refreshed"), []byte(at.Format(time.RFC3339Nano)+"\n")); err != nil {
		return err
	}
	if c.evidenceReady != nil {
		c.evidenceReady("head invalidation")
	}
	return nil
}

// forgetEvidence is called under the repository gate at structural boundaries.
func (c *Cache) forgetEvidence(p string) {
	c.answers.mu.Lock()
	defer c.answers.mu.Unlock()
	s := c.answers.stores[p]
	if s == nil {
		s = &headState{}
		c.answers.stores[p] = s
	}
	s.invalidate()
	s.identity = evidenceIdentity{}
}
