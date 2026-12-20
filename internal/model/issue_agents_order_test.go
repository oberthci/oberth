package model

import (
	"reflect"
	"strconv"
	"testing"
	"time"
)

func TestOnlineAgentOrderingRetainsEveryTieBreak(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rows := []OnlineAgent{
		{Agent: "zeta", Host: "node", Issues: []int64{1}, LastSeen: now.Add(time.Minute)},
		{Agent: "alpha", Host: "first", Issues: []int64{4}, LastSeen: now},
		{Agent: "alpha", Host: "first", Issues: []int64{2}, LastSeen: now},
		{Agent: "alpha", Host: "second", Issues: []int64{3}, LastSeen: now},
		{Agent: "beta", Host: "first", Issues: []int64{5}, LastSeen: now},
		{Agent: "alpha", Host: "first", Issues: []int64{6}, LastSeen: now.Add(-time.Minute)},
	}
	agents := map[string]OnlineAgent{}
	for i, row := range rows {
		agents[strconv.Itoa(i)] = row
	}
	got := OnlineAgents(agents, true)
	if !reflect.DeepEqual(got.Rows, rows) {
		t.Fatalf("agent ordering changed: got %+v, want %+v", got.Rows, rows)
	}
}

func TestOnlineAgentsIgnoreRunKeptClaimExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	claims := map[int64]IssueLock{
		1: {Owner: "worker", RunLive: true, ExpiresAt: now.Add(time.Second)},
		2: {Owner: "worker", ExpiresAt: now.Add(1500 * time.Millisecond)},
		3: {Owner: "worker", ExpiresAt: now.Add(-time.Second)},
	}
	online := OnlineAgents(IssueAgents(claims, now), false)
	if online.Count != 1 || online.NextExpirySeconds != 1.5 {
		t.Fatalf("want one agent with a 1.5 second deadline: %+v", online)
	}
	online = OnlineAgents(IssueAgents(claims, now.Add(1500*time.Millisecond)), false)
	if online.Count != 1 || online.NextExpirySeconds != 0 {
		t.Fatalf("want one agent kept by its live run with no deadline: %+v", online)
	}
}
