package model

import (
	"strings"
	"testing"
	"time"
)

func TestHoldParticipationWords(t *testing.T) {
	now := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	p := HoldParticipant{Label: "lane", Host: "box", At: now.Add(-time.Minute), Working: true}
	for _, tc := range []struct {
		name, want string
		people     []HoldParticipant
		waiting    bool
	}{
		{"nobody", "held; no agent waiting; ends 10:20 UTC", nil, false},
		{"waiting", "held; agent waiting; ends 10:20 UTC", nil, true},
		{"told", "told lane 1 min ago", []HoldParticipant{{Label: p.Label, Host: p.Host, ToldAt: &p.At}}, false},
		{"working", "lane is on it, last action 1 min ago", []HoldParticipant{p}, false},
		{"ended", "lane session ended 09:59", []HoldParticipant{{Label: p.Label, Host: p.Host, Working: true, EndedAt: &p.At}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := HoldReason(now, now.Add(20*time.Minute), tc.people, tc.waiting)
			if got != tc.want || strings.ContainsAny(got, "\r\n") {
				t.Fatal(got)
			}
		})
	}
	seconds := int64(120)
	expected := now.Add(time.Minute)
	p.ExpectS, p.ExpectedAt = &seconds, &expected
	if got := HoldReason(now, expected, []HoldParticipant{p}, false); got != "lane is on it, expects 2 min" {
		t.Fatal(got)
	}
	if got := HoldReason(now.Add(3*time.Minute), expected, []HoldParticipant{p}, false); got != "lane is on it, 2 min over" {
		t.Fatal(got)
	}
}

func TestHoldParticipationEndTimeIsUTC(t *testing.T) {
	now := time.Date(2026, 1, 2, 11, 0, 0, 0, time.FixedZone("local", 3600))
	for _, waiting := range []bool{false, true} {
		got := HoldReason(now, now.Add(20*time.Minute), nil, waiting)
		if !strings.HasSuffix(got, "ends 10:20 UTC") {
			t.Fatal(got)
		}
	}
}

func TestValidHoldClientName(t *testing.T) {
	for _, name := range []string{"", strings.Repeat("é", 32)} {
		if !ValidHoldClientName(name) {
			t.Errorf("valid client name rejected: %q", name)
		}
	}
	for _, name := range []string{"\xff", "example\nclient", strings.Repeat("é", 32) + "a"} {
		if ValidHoldClientName(name) {
			t.Errorf("invalid client name accepted: %q", name)
		}
	}
}

func TestHoldReasonSeparatesSameLabelOnDifferentHosts(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	looked := map[string]time.Time{"looked": now}
	for _, tc := range []struct {
		name, want string
		people     []HoldParticipant
	}{
		{"working", "lane is on it, last action 0s ago; lane (2) is on it, last action 0s ago", []HoldParticipant{{Label: "lane", Host: "box-a", At: now, Working: true}, {Label: "lane", Host: "box-b", At: now, Working: true}}},
		{"only the second works", "lane (2) is on it, last action 0s ago", []HoldParticipant{{Label: "lane", Host: "box-a", ToldAt: &now}, {Label: "lane", Host: "box-b", At: now, Working: true}}},
		{"no label", "agent looked 0s ago; agent (2) looked 0s ago", []HoldParticipant{{Host: "box-a", At: now, Actions: looked}, {Host: "box-b", At: now, Actions: looked}}},
		{"told", "told lane 0s ago; told lane (2) 0s ago; told helper 0s ago", []HoldParticipant{{Label: "lane", Host: "box-a", ToldAt: &now}, {Label: "lane", Host: "box-b", ToldAt: &now}, {Label: "helper", Host: "box-b", ToldAt: &now}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HoldReason(now, now, tc.people, false); got != tc.want {
				t.Fatal(got)
			}
		})
	}
}
