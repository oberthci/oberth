package api

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

const webCommandVendor = "web"

func workLeaseRequired(r *http.Request) *publicerr.Error {
	remedy := "Run sh fetch-oberth --force, then reconnect or repeat the command."
	if r.Header.Get(apicontract.CommandLeaseVendorHeader) == webCommandVendor {
		remedy = "Reload the page."
	}
	return publicerr.New(publicerr.Forbidden, apicontract.AgentLeaseRequiredReason, remedy, nil)
}

func leaseLimitReached() *publicerr.Error {
	return publicerr.New(publicerr.Unavailable, fmt.Sprintf("Agent lease limit reached (%d per uplink).", stateport.AgentLeaseUplinkLimit),
		"End an agent connection or command, or wait 15 minutes for an unused lease to expire, then try again.", nil)
}

// commandRequests counts the running requests of each command row.
type commandRequests struct {
	mu   sync.Mutex
	live map[string]int
}

func (q *commandRequests) add(key string, n int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.live == nil {
		q.live = map[string]int{}
	}
	if q.live[key] += n; q.live[key] == 0 {
		delete(q.live, key)
	}
}

func (q *commandRequests) busy(key string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.live[key] > 0
}

func commandBooking(r *http.Request, c apicontract.Caller) (stateport.AgentLease, error) {
	label := model.IssueSession{Agent: r.Header.Get(apicontract.CommandLeaseAgentHeader), Host: r.Header.Get(apicontract.CommandLeaseHostHeader)}
	if !label.Valid() {
		return stateport.AgentLease{}, publicerr.New(publicerr.InvalidInput, "Invalid command agent label.", "Check OBERTH_AGENT and repeat the command.", nil)
	}
	label = label.ForActor(c.Actor.Identity)
	vendor := r.Header.Get(apicontract.CommandLeaseVendorHeader)
	if vendor != webCommandVendor {
		vendor = model.LeaseVendor(vendor)
	}
	key := commandLeaseKey(c.CredentialID, label, vendor)
	return stateport.AgentLease{Key: key, Credential: c.CredentialID, Label: label, Vendor: model.LeaseVendor(vendor), Source: "cli", Scope: c.Actor.Scope}, nil
}

func commandLeaseKey(credential string, label model.IssueSession, vendor string) string {
	return apicontract.SecretDigest("command\x00" + credential + "\x00" + label.Key() + "\x00" + vendor)
}

func (s *Server) admitWork(w http.ResponseWriter, r *http.Request, c apicontract.Caller, operation string) (apicontract.Caller, error) {
	store, enabled := s.config.AgentLeases.(stateport.CommandAgentLeases)
	if !enabled || !apicontract.CommandNeedsLease(operation) || c.AgentLease.ID != "" || metricsOnly(c) {
		return c, nil
	}
	agent := c.Actor.Kind == "agent"
	value := r.Header.Get(apicontract.CommandLeaseHeader)
	if !agent && (value == "" || r.Header.Get(apicontract.CommandLeaseVendorHeader) == webCommandVendor) {
		return c, nil
	}
	lease, err := s.bookCommand(r, c, store, operation)
	if err != nil {
		if !agent {
			// A person needs no lease: a full or failing table refuses only agents.
			return c, nil
		}
		return c, err
	}
	w.Header().Set(apicontract.AgentLeaseIDHeader, lease.ID)
	c.AgentLease, c.Agent, c.Host, c.AgentVendor = lease, lease.Label.Agent, lease.Label.Host, lease.Vendor
	return c, nil
}

func (s *Server) bookCommand(r *http.Request, c apicontract.Caller, store stateport.CommandAgentLeases, operation string) (stateport.AgentLease, error) {
	mode, member, _ := strings.Cut(r.Header.Get(apicontract.CommandLeaseHeader), " ")
	if mode != "book" || !validLeaseSessionID(member) || len(r.Header.Values(apicontract.CommandLeaseHeader)) != 1 {
		return stateport.AgentLease{}, workLeaseRequired(r)
	}
	booking, err := commandBooking(r, c)
	if err != nil {
		return booking, err
	}
	if r.Header.Get(apicontract.CommandLeaseVendorHeader) == webCommandVendor && s.config.Registry != nil && s.config.Registry.entries[operation].meta.Mutation {
		// The vendor header is client-set: a change books outside the page key, so no agent hides its work from the roster.
		booking.Key = commandLeaseKey(c.CredentialID, booking.Label, booking.Vendor)
	}
	now := s.config.Runtime.Now()
	booking.ID, booking.Started = rand.Text(), now
	booking.Action = model.AgentAction{Operation: operation, At: now}
	ctx := r.Context()
	s.commands.add(booking.Key, 1)
	context.AfterFunc(ctx, func() { s.commands.add(booking.Key, -1) })
	if c.Actor.Kind != "agent" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	lease, err := store.CommandAgentLease(ctx, booking, apicontract.SecretDigest(member), s.commands.busy)
	if err == nil && lease.ID == "" {
		err = leaseLimitReached()
	}
	return lease, err
}

// keepCommandLease renews the row during one long request. The credential alone
// decides whether that request goes on.
func (s *Server) keepCommandLease(r *http.Request, c apicontract.Caller) {
	store, ok := s.config.AgentLeases.(stateport.CommandAgentLeases)
	if !ok {
		return
	}
	_, member, _ := strings.Cut(r.Header.Get(apicontract.CommandLeaseHeader), " ")
	lease := c.AgentLease
	lease.Action.At = s.config.Runtime.Now()
	if _, err := store.CommandAgentLease(r.Context(), lease, apicontract.SecretDigest(member), s.commands.busy); err != nil {
		s.config.FailureLog.WarnContext(r.Context(), "Command lease renewal failed")
	}
}

func (s *Server) commandLeaseEnd(w http.ResponseWriter, r *http.Request, c apicontract.Caller) {
	mode, member, _ := strings.Cut(r.Header.Get(apicontract.CommandLeaseHeader), " ")
	if store, ok := s.config.AgentLeases.(stateport.CommandAgentLeases); ok && mode == "end" && validLeaseSessionID(member) {
		booking, err := commandBooking(r, c)
		if err == nil {
			err = store.EndCommandAgentLease(r.Context(), booking.Key, apicontract.SecretDigest(member), s.config.Runtime.Now())
		}
		if err != nil {
			s.writeError(w, r, err, 0)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) leasedEndpoint(operation string, next endpoint) endpoint {
	return func(w http.ResponseWriter, r *http.Request, c apicontract.Caller) {
		c, err := s.admitWork(w, r, c, operation)
		if err != nil {
			s.writeError(w, r, err, 0)
			return
		}
		next(w, r.WithContext(withAgentLease(r.Context(), c)), c)
	}
}
