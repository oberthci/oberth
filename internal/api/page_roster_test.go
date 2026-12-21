package api

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type pageRosterStore struct {
	stateport.AgentLeases
	rows []stateport.AgentLeaseObservation
}

func (s pageRosterStore) LiveAgentLeases(context.Context, time.Time) ([]stateport.AgentLeaseObservation, error) {
	return s.rows, nil
}

func TestPageBookingsStayOutOfStatusAndIssueRows(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "worker", Kind: "agent"}, CredentialID: "fixture-credential"}
	req := httptest.NewRequest("GET", "/api/issues", nil)
	var rows []stateport.AgentLeaseObservation
	for _, vendor := range []string{"web", "cli", "other"} {
		req.Header.Set(apicontract.CommandLeaseVendorHeader, vendor)
		req.Header.Set(apicontract.CommandLeaseAgentHeader, vendor+"-fixture")
		booking, err := commandBooking(req, caller)
		if err != nil {
			t.Fatal(err)
		}
		booking.Issue = 1
		rows = append(rows, stateport.AgentLeaseObservation{AgentLease: booking, Upstream: "origin", ExpiresAt: now.Add(time.Minute)})
	}
	s := Server{config: Config{AgentLeases: pageRosterStore{rows: rows}}}
	q := apicontract.AgentRosterQuery{Now: now, IssueBookings: map[int64]map[string]model.OnlineAgent{1: nil}}
	got, err := s.bookedAgents(t.Context(), q)
	if err != nil || len(got) != 2 || len(q.IssueBookings[1]) != 2 {
		t.Fatalf("Status roster has %d agents, Issue roster has %d, want two in each: %v", len(got), len(q.IssueBookings[1]), err)
	}
	for _, key := range []string{rows[1].Key, rows[2].Key} {
		if _, ok := got[key]; !ok {
			t.Errorf("real agent booking is missing: %s", key)
		}
	}
}

type pageBookingStore struct {
	pageRosterStore
	booked *[]stateport.AgentLeaseObservation
}

func (s pageBookingStore) CommandAgentLease(_ context.Context, lease stateport.AgentLease, _ string, _ func(string) bool) (stateport.AgentLease, error) {
	lease.ID = lease.Key
	*s.booked = append(*s.booked, stateport.AgentLeaseObservation{AgentLease: lease, Upstream: "origin", ExpiresAt: lease.Started.Add(time.Minute)})
	return lease, nil
}

func (s pageBookingStore) EndCommandAgentLease(context.Context, string, string, time.Time) error {
	return nil
}

func (s pageBookingStore) LiveAgentLeases(context.Context, time.Time) ([]stateport.AgentLeaseObservation, error) {
	return *s.booked, nil
}

// The vendor header is client-set: an agent that claims to be a page shows once it changes something.
func TestAgentClaimingPageVendorShowsWhenItActs(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	registry := &Registry{entries: map[string]Tool{"run_get": {}, "run_cancel": {meta: apicontract.Metadata{Name: "run_cancel", Mutation: true}}}}
	var booked []stateport.AgentLeaseObservation
	s := Server{config: Config{AgentLeases: pageBookingStore{booked: &booked}, Registry: registry, Runtime: Runtime{Now: func() time.Time { return now }}}}
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "worker", Kind: "agent"}, CredentialID: "fixture-credential"}
	for operation, want := range map[string]int{"run_get": 0, "run_cancel": 1} {
		booked = nil
		req := httptest.NewRequest("GET", "/api/runs", nil)
		req.Header.Set(apicontract.CommandLeaseVendorHeader, webCommandVendor)
		req.Header.Set(apicontract.CommandLeaseHeader, "book page-fixture-session")
		if _, err := s.admitWork(httptest.NewRecorder(), req, caller, operation); err != nil || len(booked) != 1 {
			t.Fatalf("%s: %d bookings: %v", operation, len(booked), err)
		}
		got, err := s.bookedAgents(t.Context(), apicontract.AgentRosterQuery{Now: now})
		if err != nil || len(got) != want {
			t.Errorf("after %s the roster has %d agents, want %d: %v", operation, len(got), want, err)
		}
	}
}
