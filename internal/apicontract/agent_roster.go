package apicontract

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// AgentRosterQuery applies the reader's issue scope and optional issue selector.
type AgentRosterQuery struct {
	Scope  stateport.IssueScope
	Issue  int64
	Now    time.Time
	Claims []stateport.AgentClaim
	// IssueBookings collects each named lease for the requested list rows.
	IssueBookings map[int64]map[string]model.OnlineAgent
	// AllIssueBookings collects the scoped bookings before list selection.
	AllIssueBookings bool
}

type AgentRoster func(context.Context, AgentRosterQuery) (map[string]model.OnlineAgent, error)

type agentRosterKey struct{}

func WithAgentRoster(ctx context.Context, roster AgentRoster) context.Context {
	return context.WithValue(ctx, agentRosterKey{}, roster)
}

func ReadAgentRoster(ctx context.Context) AgentRoster {
	roster, _ := ctx.Value(agentRosterKey{}).(AgentRoster)
	return roster
}
