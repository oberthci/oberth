package service

import (
	"context"
	"strings"
	"sync"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/gitport"
)

type nextReadKey struct{}

type nextRead struct {
	mu       sync.Mutex
	policies map[string]promotionPolicySnapshot
}

// A fresh frame belongs to one authorized read, never to a prepared call,
// service, or completed request. It shares raw facts, including read failures.
func withNextRead(ctx context.Context) context.Context {
	return context.WithValue(ctx, nextReadKey{}, &nextRead{})
}

func (s *Service) advicePromotionPolicy(ctx context.Context, a actor.Actor, repo, sha string) (gitport.Ref, promotionPolicy, error) {
	frame, _ := ctx.Value(nextReadKey{}).(*nextRead)
	if frame == nil {
		return s.callerPolicy(ctx, a, repo, sha)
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
	value := s.promotionSnapshot(ctx, repo)
	n.policies[repo] = value
	return value
}

// DefaultFile's valid identity comes from a successful fresh checkout. A
// subsequent policy-file read/parse failure cannot forbid an otherwise legal push.
func (s *Service) adviceDefaultBranch(ctx context.Context, repo string) (string, error) {
	frame, _ := ctx.Value(nextReadKey{}).(*nextRead)
	if frame == nil {
		return s.c.Source.DefaultBranch(ctx, repo)
	}
	snapshot := frame.policy(ctx, s, repo)
	if snapshot.head.Validate() != nil || !strings.HasPrefix(snapshot.head.Name, "refs/heads/") {
		if snapshot.err != nil {
			return "", snapshot.err
		}
		return "", refuse(promotionHeadInvalid)
	}
	return snapshot.head.Name, nil
}
