package apicontract

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
)

// AgentPresence exposes only scoped observations of transport-owned memory.
type AgentPresence interface {
	ObserveAgents(actor.Actor, time.Time, map[string]model.OnlineAgent)
	Online(actor.Actor, time.Time) model.AgentsOnline
	LastCall(actor.Actor, string, string, time.Time) *model.IssueActivity
}

type presenceKey struct{}

func WithAgentPresence(ctx context.Context, p AgentPresence) context.Context {
	return context.WithValue(ctx, presenceKey{}, p)
}

func Presence(ctx context.Context) AgentPresence {
	p, _ := ctx.Value(presenceKey{}).(AgentPresence)
	return p
}
