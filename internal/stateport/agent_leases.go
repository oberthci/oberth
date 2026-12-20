package stateport

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

const AgentLeaseTTL = 15 * time.Minute

// AgentLeaseUplinkLimit bounds the live bridges and helpers of one uplink.
const AgentLeaseUplinkLimit = 64

// AgentLease binds a bridge booking to its authenticated uplink.
type AgentLease struct {
	ID, Credential, Session  string
	Key, Bridge, TokenDigest string `json:"-"`
	Started                  time.Time
	Action                   model.AgentAction
	Label                    model.IssueSession
	Vendor                   string
	Scope                    []string
	Issue                    int64
	Source                   string               `json:",omitempty"`
	Group                    string               `json:",omitempty"`
	KeepUntil                time.Time            `json:"-"`
	Members                  map[string]time.Time `json:",omitempty"`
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
	Upstream, Repo string
}

type AgentLeases interface {
	// BookAgentLease checks the parent digest for children and returns false when
	// capacity or the bridge lifetime prevents registration.
	BookAgentLease(context.Context, string, AgentLease, string) (bool, error)
	AgentLeaseByToken(context.Context, string, time.Time) (AgentLease, error)
	RenewAgentLease(context.Context, AgentLease, model.AgentAction) error
	EndAgentLease(context.Context, AgentLease) (bool, error)
	LiveAgentLeases(context.Context, time.Time) ([]AgentLeaseObservation, error)
	RecordLeaseRunRead(context.Context, string, string, string) error
}

type CommandAgentLeases interface {
	CommandAgentLease(context.Context, AgentLease, string, bool) (AgentLease, error)
	CommandAgentLeaseLive(context.Context, AgentLease, string, time.Time) bool
	EndCommandAgentLease(context.Context, string, string, time.Time) error
}

type agentLeaseAttributionKey struct{}

type agentLeaseAudit struct {
	owner string
	value model.AgentLeaseAttribution
}

// WithAgentLease attributes audit facts to a lease already verified at admission.
func WithAgentLease(ctx context.Context, owner string, a model.AgentLeaseAttribution) context.Context {
	return context.WithValue(ctx, agentLeaseAttributionKey{}, agentLeaseAudit{owner, a})
}

func AgentLeaseAttribution(ctx context.Context, owner string) model.AgentLeaseAttribution {
	a, _ := ctx.Value(agentLeaseAttributionKey{}).(agentLeaseAudit)
	if owner == a.owner {
		return a.value
	}
	return model.AgentLeaseAttribution{}
}
