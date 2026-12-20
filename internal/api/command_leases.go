package api

import (
	"crypto/rand"
	"net/http"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func workLeaseRequired() *publicerr.Error {
	return publicerr.New(publicerr.Forbidden, "This request needs an agent lease.", "Run sh fetch-oberth --force, then reconnect or repeat the command.", nil)
}

func commandBooking(r *http.Request, c apicontract.Caller) (stateport.AgentLease, error) {
	label := model.IssueSession{Agent: r.Header.Get(apicontract.CommandLeaseAgentHeader), Host: r.Header.Get(apicontract.CommandLeaseHostHeader)}
	if !label.Valid() {
		return stateport.AgentLease{}, publicerr.New(publicerr.InvalidInput, "Invalid command agent label.", "Check OBERTH_AGENT and repeat the command.", nil)
	}
	label = label.ForActor(c.Actor.Identity)
	vendor := r.Header.Get(apicontract.CommandLeaseVendorHeader)
	if vendor != "web" {
		vendor = model.LeaseVendor(vendor)
	}
	key := apicontract.SecretDigest("command\x00" + c.CredentialID + "\x00" + label.Key() + "\x00" + vendor)
	return stateport.AgentLease{Key: key, Credential: c.CredentialID, Label: label, Vendor: model.LeaseVendor(vendor), Source: "cli", Scope: c.Actor.Scope}, nil
}

func (s *Server) admitWork(w http.ResponseWriter, r *http.Request, c apicontract.Caller, operation string) (apicontract.Caller, error) {
	store, enabled := s.config.AgentLeases.(stateport.CommandAgentLeases)
	if !enabled || !apicontract.CommandNeedsLease(operation) || c.AgentLease.ID != "" || metricsOnly(c) {
		return c, nil
	}
	agent := c.Actor.Kind == "agent"
	value := r.Header.Get(apicontract.CommandLeaseHeader)
	if !agent && (value == "" || r.Header.Get(apicontract.CommandLeaseVendorHeader) == "web") {
		return c, nil
	}
	mode, member, _ := strings.Cut(value, " ")
	if !commandLeaseHeaderValid(r, mode, member) {
		return c, workLeaseRequired()
	}
	booking, err := commandBooking(r, c)
	if err != nil {
		return c, err
	}
	now := s.config.Runtime.Now()
	booking.ID, booking.Started = rand.Text(), now
	booking.Action = model.AgentAction{Operation: operation, At: now}
	lease, err := store.CommandAgentLease(r.Context(), booking, apicontract.SecretDigest(member), mode == "book")
	if err != nil {
		if s.config.Classify(err).Code() == publicerr.Forbidden {
			err = publicerr.New(publicerr.Forbidden, "Command lease expired.", "Run the command again.", nil)
		}
		return c, err
	}
	w.Header().Set(apicontract.AgentLeaseIDHeader, lease.ID)
	c.AgentLease, c.Agent, c.Host, c.AgentVendor = lease, lease.Label.Agent, lease.Label.Host, lease.Vendor
	return c, nil
}

func commandLeaseHeaderValid(r *http.Request, mode, member string) bool {
	return validLeaseSessionID(member) && (mode == "book" || mode == "use") && len(r.Header.Values(apicontract.CommandLeaseHeader)) == 1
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
