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
	// Filter requests all scoped bookings before list selection.
	Filter *IssueBookingSnapshot
}

// IssueBookingSnapshot keeps one list's matching labels and roster together.
// The issue store supplies claims only after filtering by the live bookings.
type IssueBookingSnapshot struct {
	Rows       map[int64]map[string]model.OnlineAgent
	WithClaims func([]stateport.AgentClaim) map[string]model.OnlineAgent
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
