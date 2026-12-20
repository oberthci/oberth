package service

import (
	"context"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/gitport"
)

type nextReadKey struct{}

type nextRead struct {
	mu            sync.Mutex
	deadline      time.Time
	policies      map[string]promotionPolicySnapshot
	defaults      map[string]defaultBranchSnapshot
	refs          map[nextRefKey]nextRefSnapshot
	latest        map[nextRefKey]string
	durableOnly   bool
	single        bool
	failureTiming bool
}

// A fresh frame belongs to one authorized read, never to a prepared call,
// service, or completed request. All advisory I/O shares one short budget.
func withNextRead(ctx context.Context, action string) context.Context {
	now := time.Now() //nolint:forbidigo // Forge I/O deadlines use wall time, independent of the domain clock.
	budget := gitport.CachedHeadWait
	// Leave time for the read and its final authority check on short requests.
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, deadline.Sub(now)/2)
	}
	single := action == "run_get" || action == "commit_status" || action == "run_wait" || action == "commit_wait"
	return context.WithValue(ctx, nextReadKey{}, &nextRead{deadline: now.Add(budget), single: single, failureTiming: action == "run_get" || action == "run_wait" || action == "commit_wait"})
}

func nextPolicyKey(repo string) string { return "next-policy:" + repo }

func (s *Service) advicePromotionPolicy(ctx context.Context, a actor.Actor, repo, sha string) (gitport.Ref, promotionPolicy, error) {
	frame := ctx.Value(nextReadKey{}).(*nextRead)
	if frame.durableOnly {
		return gitport.Ref{}, promotionPolicy{}, refuse(unavailable)
	}
	return frame.policy(ctx, s, repo).caller(a, repo, sha)
}

func (n *nextRead) policy(ctx context.Context, s *Service, repo string) promotionPolicySnapshot {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.policies == nil {
		n.policies = make(map[string]promotionPolicySnapshot)
	}
	if value, ok := n.policies[repo]; ok {
		return value
	}
	read, cancel := context.WithDeadline(ctx, n.deadline)
	defer cancel()
	value := promotionPolicySnapshot{err: read.Err()}
	if value.err == nil {
		cached, err := s.nextPolicies.load(read, s, nextPolicyKey(repo), func() promotionPolicySnapshot {
			if s.c.AdviceFile == nil {
				return promotionPolicySnapshot{err: refuse(unavailable)}
			}
			head, policy, invalid, err := decodePromotionPolicy(s.c.AdviceFile(read, repo, ".oberth/promotion.yaml"))
			return promotionPolicySnapshot{head, policy, invalid, err}
		})
		value = cached
		if err != nil {
			value.err = err
		}
	}
	n.policies[repo] = value
	return value
}

// The protected branch is configuration, independent of forge availability.
// Keep it separate from the upstream policy head and cache failures as well.
type defaultBranchSnapshot struct {
	name string
	err  error
}

func (s *Service) adviceDefaultBranch(ctx context.Context, repo string) (string, error) {
	frame := ctx.Value(nextReadKey{}).(*nextRead)
	frame.mu.Lock()
	defer frame.mu.Unlock()
	if frame.defaults == nil {
		frame.defaults = make(map[string]defaultBranchSnapshot)
	}
	if value, ok := frame.defaults[repo]; ok {
		return value.name, value.err
	}
	read, cancel := context.WithDeadline(ctx, frame.deadline)
	defer cancel()
	value := defaultBranchSnapshot{err: read.Err()}
	if value.err == nil {
		value.name, value.err = s.c.Source.DefaultBranch(read, repo)
	}
	frame.defaults[repo] = value
	return value.name, value.err
}

type nextRefKey struct{ repo, ref string }
type nextRefSnapshot struct {
	ref gitport.Ref
	err error
}

func (s *Service) adviceRef(ctx context.Context, repo, ref string) (gitport.Ref, error) {
	frame := ctx.Value(nextReadKey{}).(*nextRead)
	if frame.durableOnly {
		return gitport.Ref{}, refuse(unavailable)
	}
	frame.mu.Lock()
	defer frame.mu.Unlock()
	if frame.refs == nil {
		frame.refs = make(map[nextRefKey]nextRefSnapshot)
	}
	key := nextRefKey{repo, ref}
	if value, ok := frame.refs[key]; ok {
		return value.ref, value.err
	}
	read, cancel := context.WithDeadline(ctx, frame.deadline)
	defer cancel()
	value := nextRefSnapshot{err: read.Err()}
	if value.err == nil {
		cached, err := s.nextRefs.load(read, s, "next-ref:"+repo+"\x00"+ref, func() nextRefSnapshot {
			if s.c.AdviceRef == nil {
				return nextRefSnapshot{err: refuse(unavailable)}
			}
			r, err := s.c.AdviceRef(read, repo, ref)
			return nextRefSnapshot{r, err}
		})
		value = cached
		if err != nil {
			value.err = err
		}
	}
	frame.refs[key] = value
	return value.ref, value.err
}
