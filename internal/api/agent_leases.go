package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Server) authenticateAgentLease(ctx context.Context, r *http.Request, c apicontract.Caller) (apicontract.Caller, error) {
	header := r.Header.Values(apicontract.AgentLeaseHeader)
	if len(header) == 0 {
		return c, nil
	}
	if len(header) != 1 {
		return apicontract.Caller{}, refusal("auth")
	}
	if r.Pattern == "POST /mcp" && header[0] == apicontract.AgentLeaseRegister {
		if s.config.AgentLeases == nil || agentLeaseEligible(c) {
			return c, nil
		}
		return apicontract.Caller{}, refusal("auth")
	}
	if r.Pattern != "POST /mcp" && !isAgentLogRoute(r.Pattern) {
		return apicontract.Caller{}, refusal("auth")
	}
	return s.resolveAgentLease(ctx, c, header[0])
}

func (s *Server) resolveAgentLease(ctx context.Context, c apicontract.Caller, token string) (apicontract.Caller, error) {
	if s.config.AgentLeases == nil || !agentLeaseEligible(c) || !validLeaseSessionID(token) {
		return apicontract.Caller{}, refusal("auth")
	}
	lease, err := s.config.AgentLeases.AgentLeaseByToken(ctx, apicontract.SecretDigest(token), s.config.Runtime.Now())
	if err != nil {
		return apicontract.Caller{}, err
	}
	if lease.Credential != c.CredentialID || lease.Label.Owner != c.Actor.Identity || !slices.Equal(lease.Scope, c.Actor.Scope) {
		return apicontract.Caller{}, refusal("auth")
	}
	c.AgentLease = lease
	c.Agent, c.Host, c.AgentVendor = lease.Label.Agent, lease.Label.Host, lease.Vendor
	return c, nil
}

func isAgentLogRoute(pattern string) bool {
	switch pattern {
	case "GET /api/runs/{run}/logs", "GET /api/runs/{run}/containerlog", "GET /api/runs/{run}/containerlog/stream":
		return true
	}
	return false
}

func agentLeaseEligible(c apicontract.Caller) bool {
	return c.Actor.Kind == "agent" && !c.Actor.Admin && c.CredentialID != "" && !c.PassiveRead && !metricsOnly(c)
}

func (s *Server) bookAgentLease(w http.ResponseWriter, r *http.Request, req rpcRequest, c apicontract.Caller) *rpcError {
	ctx := r.Context()
	if s.config.AgentLeases == nil || !agentLeaseEligible(c) {
		return nil
	}
	booking := stateport.AgentLease{Scope: c.Actor.Scope}
	if json.Unmarshal(req.Metadata().Meta[apicontract.AgentBookingMeta], &booking.Issue) != nil || booking.Issue < 0 {
		return nil
	}
	session, label := leaseSessionLabel(req, c.Actor.Identity)
	if session == "" {
		problem := publicerr.New(publicerr.InvalidInput, "Invalid agent booking session.", "Use an OBERTH_AGENT label of 1-24 ASCII letters, digits, dots, hyphens or underscores starting with a letter or digit.", nil)
		return &rpcError{-32602, problem.Reason(), problem}
	}
	booking.Credential, booking.Session = c.CredentialID, session
	booking.Label = label
	booking.Vendor = model.IssueAgentVendor(clientName(req))
	key, ok := agentBookingKey(&booking, c.AgentLease)
	if !ok {
		problem := refusal("forbidden")
		return &rpcError{-32000, problem.Reason(), problem}
	}
	token := rand.Text()
	booking.ID, booking.TokenDigest = rand.Text(), apicontract.SecretDigest(token)
	booking.Started = s.config.Runtime.Now()
	booking.Action = model.AgentAction{Operation: req.Method, At: booking.Started}
	accepted, err := s.config.AgentLeases.BookAgentLease(ctx, key, booking, c.AgentLease.TokenDigest)
	if err != nil {
		s.config.FailureLog.WarnContext(ctx, "Agent lease registration failed")
		problem := publicerr.New(publicerr.Unavailable, "Agent booking unavailable.", "Initialize again after storage recovers.", nil)
		return &rpcError{-32000, problem.Reason(), problem}
	}
	if !accepted {
		problem := publicerr.New(publicerr.Unavailable, "Agent booking capacity reached.", "Close a tools bridge or wait for a booking to expire before initializing again.", nil)
		return &rpcError{-32000, problem.Reason(), problem}
	}
	w.Header().Set(apicontract.AgentLeaseHeader, token)
	w.Header().Set(apicontract.AgentLeaseIDHeader, booking.ID)
	w.Header().Set(apicontract.AgentLeaseLabelHeader, booking.Label.Agent)
	return nil
}

func agentBookingKey(booking *stateport.AgentLease, root stateport.AgentLease) (string, bool) {
	if root.ID == "" {
		return apicontract.SecretDigest(booking.Credential + "\x00" + booking.Session), true
	}
	if root.Bridge != "" || root.Session != booking.Session ||
		root.Label.Agent == booking.Label.Agent || root.Label.Host != booking.Label.Host {
		return "", false
	}
	booking.Bridge, booking.Issue, booking.Vendor = root.Key, root.Issue, root.Vendor
	return apicontract.SecretDigest(root.Key + "\x00" + booking.Label.Agent), true
}

func withAgentLease(ctx context.Context, c apicontract.Caller) context.Context {
	lease := c.AgentLease
	if lease.ID == "" {
		return ctx
	}
	return stateport.WithAgentLease(ctx, c.Actor.Identity, model.AgentLeaseAttribution{
		ID: lease.ID, Agent: lease.Label.Agent, Host: lease.Label.Host, Issue: lease.Issue,
	})
}

func (s *Server) renewAgentLease(ctx context.Context, c apicontract.Caller, operation string) error {
	if c.AgentLease.ID == "" || operation == "" {
		return nil
	}
	return s.config.AgentLeases.RenewAgentLease(ctx, c.AgentLease, model.AgentAction{Operation: operation, At: s.config.Runtime.Now()})
}

func (s *Server) auditAgentRead(ctx context.Context, c apicontract.Caller, value any, err error) error {
	if err != nil || c.AgentLease.ID == "" {
		return err
	}
	switch result := value.(type) {
	case apicontract.LogResult:
		return s.recordAgentRead(ctx, c, "run.logs", result.ID)
	case apicontract.RunPatch:
		return s.recordAgentRead(ctx, c, "run.patch", result.RunID)
	}
	return nil
}

func (s *Server) recordAgentRead(ctx context.Context, c apicontract.Caller, action, run string) error {
	if c.AgentLease.ID == "" || run == "" {
		return nil
	}
	return s.config.AgentLeases.RecordLeaseRunRead(ctx, c.Actor.Identity, action, run)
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
	for _, v := range leases {
		if row, ok := bookedAgent(v, q); ok {
			out[v.Key] = row
		}
	}
	return out, nil
}

func bookedAgent(v stateport.AgentLeaseObservation, q apicontract.AgentRosterQuery) (model.OnlineAgent, bool) {
	booker := repositoryBookingScope((actor.Actor{Scope: v.Scope}).RepositoryGrant())
	if booker != nil && len(booker) == 0 || !presenceOverlap(actor.Actor{Scope: q.Scope.Upstreams}, actor.Actor{Scope: booker}) {
		return model.OnlineAgent{}, false
	}
	var issues []int64
	if v.Issue != 0 && q.Scope.IncludesIssue(v.Upstream, v.Repo) && (stateport.IssueScope{Upstreams: booker}).IncludesIssue(v.Upstream, v.Repo) {
		issues = []int64{v.Issue}
	}
	if q.Issue != 0 && !slices.Contains(issues, q.Issue) {
		return model.OnlineAgent{}, false
	}
	return model.OnlineAgent{State: "connected", Agent: v.Label.Agent, Host: v.Label.Host, Vendor: v.Vendor,
		Issues: issues, StartedAt: v.Started, LastSeen: v.Action.At, LastAction: &v.Action}, true
}

func repositoryBookingScope(scope []string) []string {
	if !slices.Contains(scope, reponame.PushOnlyScope) {
		return scope
	}
	return slices.DeleteFunc(slices.Clone(scope), func(v string) bool { return v == reponame.PushOnlyScope })
}
