package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sync"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/stateport"
)

type agentLeaseCallKey struct{}

type agentLeaseCall struct {
	once    sync.Once
	renewal stateport.AgentLeaseRenewal
}

func (s *Server) prepareAgentLease(ctx context.Context, req rpcRequest, c apicontract.Caller) *agentLeaseCall {
	if s.config.AgentLeases == nil || req.Method == "server/discover" || !agentLeaseEligible(c) {
		return nil
	}
	key, _ := agentLeaseSession(req, c)
	if key == "" {
		return nil
	}
	switch {
	case req.Method == apicontract.SessionEndMethod && len(req.ID) == 0:
		s.agentLeaseError(ctx, s.config.AgentLeases.EndAgentLease(ctx, key))
	case len(req.ID) != 0:
		if operation := s.rpcOperation(req); operation != "" {
			return &agentLeaseCall{renewal: stateport.AgentLeaseRenewal{Key: key, Scope: c.Actor.Scope, Action: model.AgentAction{Operation: operation}}}
		}
	}
	return nil
}

func agentLeaseEligible(c apicontract.Caller) bool {
	return c.Actor.Kind == "agent" && !c.Actor.Admin && c.CredentialID != "" && !c.PassiveRead
}

func agentLeaseSession(req rpcRequest, c apicontract.Caller) (string, model.IssueSession) {
	id, label := leaseSessionLabel(req, c.Actor.Identity)
	if id == "" {
		return "", label
	}
	digest := sha256.Sum256([]byte(c.CredentialID + "\x00" + id))
	return hex.EncodeToString(digest[:]), label
}

func (s *Server) bookAgentLease(ctx context.Context, req rpcRequest, c apicontract.Caller) *rpcError {
	if s.config.AgentLeases == nil || !agentLeaseEligible(c) {
		return nil
	}
	booking := stateport.AgentLease{Scope: c.Actor.Scope, SessionRef: c.LeaseSession}
	if json.Unmarshal(req.Metadata().Meta[apicontract.AgentBookingMeta], &booking.Issue) != nil || booking.Issue < 0 {
		return nil
	}
	key, label := agentLeaseSession(req, c)
	if key == "" {
		problem := publicerr.New(publicerr.InvalidInput, "Invalid agent booking session.", "Use an OBERTH_AGENT label of 1-24 ASCII letters, digits, dots, hyphens or underscores starting with a letter or digit.", nil)
		return &rpcError{-32602, problem.Reason(), problem}
	}
	booking.Label = label
	booking.Vendor = model.IssueAgentVendor(clientName(req))
	booking.Started = s.config.Runtime.Now()
	booking.Action = model.AgentAction{Operation: req.Method, At: booking.Started}
	accepted, err := s.config.AgentLeases.BookAgentLease(ctx, key, booking)
	if err != nil {
		s.agentLeaseError(ctx, err)
		problem := publicerr.New(publicerr.Unavailable, "Agent booking unavailable.", "Initialize again after storage recovers.", nil)
		return &rpcError{-32000, problem.Reason(), problem}
	}
	if !accepted {
		problem := publicerr.New(publicerr.Unavailable, "Agent booking capacity reached.", "Close a tools bridge or wait for a booking to expire before initializing again.", nil)
		return &rpcError{-32000, problem.Reason(), problem}
	}
	return nil
}

func (s *Server) renewAgentLease(ctx context.Context) {
	if call, _ := ctx.Value(agentLeaseCallKey{}).(*agentLeaseCall); call != nil {
		call.once.Do(func() {
			renewal := call.renewal
			renewal.Action.At = s.config.Runtime.Now()
			s.agentLeaseError(ctx, s.config.AgentLeases.RenewAgentLease(ctx, renewal))
		})
	}
}

func (s *Server) agentLeaseError(ctx context.Context, err error) {
	if err != nil {
		s.config.FailureLog.WarnContext(ctx, "Agent lease observation failed")
	}
}

func (s *Server) bookedAgents(ctx context.Context, q apicontract.AgentRosterQuery) (map[string]model.OnlineAgent, error) {
	out := map[string]model.OnlineAgent{}
	q.Scope.Upstreams = repositoryBookingScope(q.Scope.Upstreams)
	if q.Scope.Upstreams != nil && len(q.Scope.Upstreams) == 0 {
		return out, nil
	}
	leases, err := s.config.AgentLeases.LiveAgentLeases(ctx, q.Now)
	if err != nil {
		return nil, err
	}
	sessions := map[string]stateport.AgentLeaseObservation{}
	for _, v := range leases {
		if row, ok := bookedAgent(v, q); ok {
			out[v.Key] = row
			if v.SessionRef != "" {
				sessions[v.SessionRef] = v
			}
		}
	}
	addBookedHelpers(out, sessions, q)
	return out, nil
}

func addBookedHelpers(rows map[string]model.OnlineAgent, sessions map[string]stateport.AgentLeaseObservation, q apicontract.AgentRosterQuery) {
	// A booking supplies its own row only while it has no visible live claims.
	active := map[string]bool{}
	for _, claim := range q.Claims {
		v, booked := sessions[claim.Lock.SessionRef]
		if !booked || claim.Lock.Owner != v.Label.Owner || !claim.Lock.Live(q.Now) {
			continue
		}
		if !q.Scope.IncludesIssue(claim.Upstream, claim.Repo) || !bookingIssueScope(v).IncludesIssue(claim.Upstream, claim.Repo) {
			continue
		}
		active[v.Key] = true
		label := claim.Lock.Session().AgentLabel()
		key := v.Key + "\x00" + label
		row, ok := rows[key]
		if !ok {
			row = rows[v.Key]
			if row.Agent != label {
				row.Agent, row.Issues = label, nil
			}
		}
		row.Issues = append(row.Issues, claim.Issue)
		rows[key] = row
	}
	for key := range active {
		delete(rows, key)
	}
	for key, row := range rows {
		slices.SortFunc(row.Issues, func(a, b int64) int { return cmp.Compare(b, a) })
		row.Issues = slices.Compact(row.Issues)
		rows[key] = row
	}
}

func bookedAgent(v stateport.AgentLeaseObservation, q apicontract.AgentRosterQuery) (model.OnlineAgent, bool) {
	booker := bookingIssueScope(v)
	if booker.Upstreams != nil && len(booker.Upstreams) == 0 || !presenceOverlap(actor.Actor{Scope: q.Scope.Upstreams}, actor.Actor{Scope: booker.Upstreams}) {
		return model.OnlineAgent{}, false
	}
	var issues []int64
	if v.Issue != 0 && q.Scope.IncludesIssue(v.Upstream, v.Repo) && booker.IncludesIssue(v.Upstream, v.Repo) {
		issues = []int64{v.Issue}
	}
	if q.Issue != 0 && !slices.Contains(issues, q.Issue) {
		return model.OnlineAgent{}, false
	}
	return model.OnlineAgent{State: "connected", Agent: v.Label.Agent, Host: v.Label.Host, Vendor: v.Vendor,
		Issues: issues, StartedAt: v.Started, LastSeen: v.Action.At, LastAction: &v.Action}, true
}

func bookingIssueScope(v stateport.AgentLeaseObservation) stateport.IssueScope {
	return stateport.IssueScope{Upstreams: repositoryBookingScope((actor.Actor{Scope: v.Scope}).RepositoryGrant())}
}

func repositoryBookingScope(scope []string) []string {
	if !slices.Contains(scope, reponame.PushOnlyScope) {
		return scope
	}
	return slices.DeleteFunc(slices.Clone(scope), func(v string) bool { return v == reponame.PushOnlyScope })
}
