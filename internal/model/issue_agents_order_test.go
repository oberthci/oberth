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
