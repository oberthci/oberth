package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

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
	caller, err := s.resolveAgentLease(ctx, c, header[0])
	if err == nil && caller.AgentLease.Source == "channel" && r.Pattern != "POST /mcp" {
		return apicontract.Caller{}, refusal("auth")
	}
	return caller, err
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
	booking := stateport.AgentLease{Scope: c.Actor.Scope, SessionRef: c.LeaseSession}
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
	if c.AgentLease.ID == "" {
		booking.Group, booking.Source = leaseRosterMetadata(req)
	} else if c.AgentLease.Source == "channel" {
		problem := refusal("forbidden")
		return &rpcError{-32000, problem.Reason(), problem}
	}
	key, ok := agentBookingKey(&booking, c.AgentLease)
	if !ok {
		problem := refusal("forbidden")
		return &rpcError{-32000, problem.Reason(), problem}
	}
	token := rand.Text()
	booking.ID, booking.TokenDigest = rand.Text(), apicontract.SecretDigest(token)
	booking.Key = key
	booking.Started = s.config.Runtime.Now()
	booking.Action = model.AgentAction{Operation: req.Method, At: booking.Started}
	accepted, err := s.saveAgentBooking(ctx, req, c, booking)
	if err != nil {
		s.config.FailureLog.WarnContext(ctx, "Agent lease registration failed")
		problem := publicerr.New(publicerr.Unavailable, "Agent booking unavailable.", "Initialize again after storage recovers.", nil)
		return &rpcError{-32000, problem.Reason(), problem}
	}
	if !accepted {
		problem := leaseLimitReached()
		return &rpcError{-32000, problem.Reason(), problem}
	}
	w.Header().Set(apicontract.AgentLeaseHeader, token)
	w.Header().Set(apicontract.AgentLeaseIDHeader, booking.ID)
	w.Header().Set(apicontract.AgentLeaseLabelHeader, booking.Label.Agent)
	return nil
}

func leaseRosterMetadata(req rpcRequest) (group, source string) {
	meta := req.Metadata().Meta
	_ = json.Unmarshal(meta[apicontract.AgentLeaseGroupMeta], &group)
	if !validLeaseSessionID(group) {
		group = ""
	}
	if json.Unmarshal(meta[apicontract.AgentLeaseSourceMeta], &source) != nil || source != "channel" {
		source = ""
	}
	return group, source
}

func (s *Server) saveAgentBooking(ctx context.Context, req rpcRequest, c apicontract.Caller, booking stateport.AgentLease) (bool, error) {
	parentDigest := c.AgentLease.TokenDigest
	if booking.Bridge == "" {
		return s.config.AgentLeases.BookAgentLease(ctx, booking.Key, booking, parentDigest)
	}
	// Discovery authenticates with the root. Publish its child's claim session only after booking.
	presence := &s.presence
	presence.registration.Lock()
	defer presence.registration.Unlock()
	c.AgentLease, c.AgentVendor = booking, booking.Vendor
	write := presence.prepareSession(req, c, booking.Started)
	booking.SessionRef = write.value.Ref
	accepted, err := s.config.AgentLeases.BookAgentLease(ctx, booking.Key, booking, parentDigest)
	if err != nil || !accepted {
		presence.undoRefresh(write)
		return accepted, err
	}
	return true, presence.saveSession(ctx, write)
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
	sessions := map[string]stateport.AgentLeaseObservation{}
	groups := rosterLeases{channels: map[string][]string{}, bridges: map[string][]string{}, agents: map[string]string{}}
	for _, v := range leases {
		row, ok := bookedAgent(v, q)
		if !ok {
			continue
		}
		addIssueBooking(q, v, row)
		if v.Bridge == "" {
			out[v.Key] = row
			groups.add(v)
		}
		if v.SessionRef != "" {
			sessions[v.SessionRef] = v
		}
	}
	finish := func(claims []stateport.AgentClaim) map[string]model.OnlineAgent {
		q.Claims = claims
		unbooked := addBookedHelpers(out, sessions, q)
		groups.merge(out)
		addClaimAgents(out, leases, unbooked, q.Now)
		sortRosterIssues(out)
		return out
	}
	if q.Filter != nil {
		q.Filter.WithClaims = finish
		return nil, nil
	}
	return finish(q.Claims), nil
}

// addIssueBooking adds a lease to the row of the issue it names, once per agent:
// the channel and the tools bridge of one agent are one name, as in the roster.
func addIssueBooking(q apicontract.AgentRosterQuery, v stateport.AgentLeaseObservation, row model.OnlineAgent) {
	bookings := q.IssueBookings
	if q.Filter != nil {
		bookings = q.Filter.Rows
	}
	rows, collect := bookings[v.Issue]
	if bookings == nil || !collect && q.Filter == nil || len(row.Issues) == 0 {
		return
	}
	if rows == nil {
		rows = map[string]model.OnlineAgent{}
		bookings[v.Issue] = rows
	}
	key := rosterAgent(v)
	if seen, ok := rows[key]; !ok || row.LastSeen.After(seen.LastSeen) {
		rows[key] = row
	}
}

// rosterLeases finds the leases that belong to one agent, so it has one row.
type rosterLeases struct {
	channels, bridges map[string][]string
	agents            map[string]string
	commands          []stateport.AgentLeaseObservation
}

func (g *rosterLeases) add(lease stateport.AgentLeaseObservation) {
	key := rosterLeaseGroup(lease)
	switch lease.Source {
	case "channel":
		g.channels[key] = append(g.channels[key], lease.Key)
	case "cli", "git":
		g.commands = append(g.commands, lease)
	default:
		g.bridges[key] = append(g.bridges[key], lease.Key)
		g.agents[rosterAgent(lease)] = lease.Key
	}
}

// merge shows commands and Git in the row of the agent's tools bridge, or in one row.
func (g *rosterLeases) merge(rows map[string]model.OnlineAgent) {
	for key, channel := range g.channels {
		if bridge := g.bridges[key]; len(channel) == 1 && len(bridge) == 1 {
			mergeLeaseRow(rows, channel[0], bridge[0])
		}
	}
	for _, v := range g.commands {
		if home, ok := g.agents[rosterAgent(v)]; ok {
			mergeLeaseRow(rows, v.Key, home)
		} else {
			g.agents[rosterAgent(v)] = v.Key
		}
	}
}

func rosterAgent(lease stateport.AgentLeaseObservation) string {
	return lease.Label.AgentKey() + "\x00" + lease.Label.Host
}

func rosterLeaseGroup(lease stateport.AgentLeaseObservation) string {
	return lease.Credential + "\x00" + lease.Label.Key() + "\x00" + lease.Group + "\x00" + strings.Join(lease.Scope, "\x00")
}

func mergeLeaseRow(rows map[string]model.OnlineAgent, from, into string) {
	merged := rows[from]
	for key, row := range rows {
		if key == into || strings.HasPrefix(key, into+"\x00") && row.Agent == merged.Agent {
			if merged.LastSeen.After(row.LastSeen) {
				row.LastSeen, row.LastAction = merged.LastSeen, merged.LastAction
			}
			row.ObserveExpiry(merged.NextExpirySeconds)
			rows[key] = row
			delete(rows, from)
			return
		}
	}
}

// addBookedHelpers returns the visible live claims that no live lease took.
func addBookedHelpers(rows map[string]model.OnlineAgent, sessions map[string]stateport.AgentLeaseObservation, q apicontract.AgentRosterQuery) []stateport.AgentClaim {
	// A booking supplies its own row only while it has no visible live claims.
	active := map[string]bool{}
	var unbooked []stateport.AgentClaim
	for _, claim := range q.Claims {
		if !claim.Lock.Live(q.Now) || !q.Scope.IncludesIssue(claim.Upstream, claim.Repo) {
			continue
		}
		v := sessions[claim.Lock.SessionRef]
		bridge := v.Key
		if v.Bridge != "" {
			bridge = v.Bridge
		}
		root, ok := rows[bridge]
		if !ok || !visibleBookedClaim(q, v, claim) {
			unbooked = append(unbooked, claim)
			continue
		}
		active[bridge] = true
		label := claim.Lock.Session().AgentLabel()
		key := bridge + "\x00" + label
		row, ok := rows[key]
		if !ok {
			row = bookedClaimAgent(root, v, label)
		}
		row.ObserveExpiry(v.ExpiresAt.Sub(q.Now).Seconds())
		row.ObserveClaimExpiry(claim.Lock, q.Now)
		row.Issues = append(row.Issues, claim.Issue)
		rows[key] = row
	}
	for key := range active {
		delete(rows, key)
	}
	return unbooked
}

// addClaimAgents adds claims by push, and claims that outlived their lease, to
// the row of the same agent. An agent without a live lease gets one row (#2647).
func addClaimAgents(rows map[string]model.OnlineAgent, leases []stateport.AgentLeaseObservation, claims []stateport.AgentClaim, now time.Time) {
	owners := map[string]string{}
	for _, v := range leases {
		owners[v.Key] = v.Label.Owner
	}
	work := map[int64]model.IssueLock{}
	for _, claim := range claims {
		key := claimAgentRow(rows, owners, claim.Lock.Session())
		if key == "" {
			work[claim.Issue] = claim.Lock
			continue
		}
		row := rows[key]
		row.ObserveClaimExpiry(claim.Lock, now)
		row.Issues = append(slices.Clone(row.Issues), claim.Issue)
		rows[key] = row
	}
	maps.Copy(rows, model.IssueAgents(work, now))
}

// claimAgentRow prefers the claim's host. A claim or lease without a host matches any.
func claimAgentRow(rows map[string]model.OnlineAgent, owners map[string]string, claim model.IssueSession) string {
	near := ""
	for _, key := range slices.Sorted(maps.Keys(rows)) {
		row := rows[key]
		lease, _, _ := strings.Cut(key, "\x00")
		if owners[lease] != claim.Owner || row.Agent != claim.AgentLabel() {
			continue
		}
		if row.Host == claim.Host {
			return key
		}
		if near == "" && (row.Host == "" || claim.Host == "") {
			near = key
		}
	}
	return near
}

func sortRosterIssues(rows map[string]model.OnlineAgent) {
	for key, row := range rows {
		slices.SortFunc(row.Issues, func(a, b int64) int { return cmp.Compare(b, a) })
		row.Issues = slices.Compact(row.Issues)
		rows[key] = row
	}
}

func visibleBookedClaim(q apicontract.AgentRosterQuery, lease stateport.AgentLeaseObservation, claim stateport.AgentClaim) bool {
	return lease.Key != "" && claim.Lock.Owner == lease.Label.Owner && claim.Lock.Live(q.Now) &&
		q.Scope.IncludesIssue(claim.Upstream, claim.Repo) && bookingIssueScope(lease).IncludesIssue(claim.Upstream, claim.Repo)
}

func bookedClaimAgent(row model.OnlineAgent, lease stateport.AgentLeaseObservation, label string) model.OnlineAgent {
	if row.Agent != label {
		row.Agent, row.Issues = label, nil
		row.LabelIsOwner = label == lease.Label.Owner
	}
	row.StartedAt, row.LastSeen, row.LastAction = lease.Started, lease.Action.At, &lease.Action
	return row
}

func bookedAgent(v stateport.AgentLeaseObservation, q apicontract.AgentRosterQuery) (model.OnlineAgent, bool) {
	// The command key distinguishes pages from other clients whose vendor is stored as "other".
	if v.Source == "cli" && v.Vendor == "other" && v.Key == commandLeaseKey(v.Credential, v.Label, webCommandVendor) {
		return model.OnlineAgent{}, false
	}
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
	row := model.OnlineAgent{State: "connected", Agent: v.Label.Agent, Host: v.Label.Host, Vendor: v.Vendor,
		LabelIsOwner: v.Label.Agent == v.Label.Owner,
		Issues:       issues, StartedAt: v.Started, LastSeen: v.Action.At, LastAction: &v.Action}
	row.ObserveExpiry(v.ExpiresAt.Sub(q.Now).Seconds())
	return row, true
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
