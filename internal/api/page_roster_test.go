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
