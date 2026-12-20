package stateport

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

const AgentLeaseTTL = 15 * time.Minute

// AgentLease is a bridge booking. Its storage key is private transport metadata.
type AgentLease struct {
	Started time.Time
	Action  model.AgentAction
	Label   model.IssueSession
	Vendor  string
	Scope   []string
	Issue   int64
	// SessionRef links claims to this booking's server-owned session generation.
	SessionRef string `json:",omitempty"`
}

// AgentClaim is a scoped issue claim before claims are grouped by display label.
type AgentClaim struct {
	Issue          int64
	Upstream, Repo string
	Lock           model.IssueLock
}

// AgentLeaseObservation supplies the current issue scope beside the booking.
type AgentLeaseObservation struct {
	AgentLease
	Key, Upstream, Repo string
}

type AgentLeaseRenewal struct {
	Key    string
	Scope  []string
	Action model.AgentAction
}

type AgentLeases interface {
	// BookAgentLease returns false without error when capacity prevents registration.
	BookAgentLease(context.Context, string, AgentLease) (bool, error)
	RenewAgentLease(context.Context, AgentLeaseRenewal) error
	EndAgentLease(context.Context, string) error
	LiveAgentLeases(context.Context, time.Time) ([]AgentLeaseObservation, error)
}
