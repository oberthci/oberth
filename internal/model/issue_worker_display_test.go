package model

import (
	"slices"
	"testing"
	"time"
)

func TestIssueWorkerDisplayPreservesSession(t *testing.T) {
	for _, tc := range []struct{ owner, agent, host, wantAgent, wantHost string }{
		{"dev-box-agy", "", "", "agy", "dev-box"},
		{"dev-box-codex", "dev-box-codex", "dev-box", "codex", "dev-box"},
		{"dev-box-claude", "claude", "dev-box", "claude", "dev-box"},
		{"dev-box-agy", "helper-a", "dev-box", "helper-a", "dev-box"},
		{"other", "custom-agy", "", "custom-agy", ""},
		{"dev-box-agy", "", "other", "dev-box-agy", "other"},
		{"install-admin", "", "", "install-admin", ""},
		{"-agy", "", "", "-agy", ""},
		{"bad.host-codex", "", "", "bad.host-codex", ""},
		{"agy@dev-box", "", "", "agy@dev-box", ""},
	} {
		lock := IssueLock{Owner: tc.owner, Agent: tc.agent, Host: tc.host}
		session := lock.Session()
		v := Issue{LastWorker: &lock, View: IssueViewIdle}
		v.ObserveListWork()
		want := tc.wantAgent
		if tc.wantHost != "" {
			want += "@" + tc.wantHost
		}
		if v.Agent != tc.wantAgent || v.Host != tc.wantHost || IssueWorkerLabel(&lock) != want ||
			!(IssueFilter{Agent: want}).MatchesAgent(&lock, "") || !lock.HeldBy(session) {
			t.Errorf("%+v shows %q on %q, want %q with unchanged session", session, v.Agent, v.Host, want)
		}
	}
}

func TestIssueWorkerDisplayKeepsDistinctClaims(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	work := map[int64]IssueLock{
		1: {Owner: "dev-box-claude", Agent: "dev-box-claude", Host: "dev-box", ExpiresAt: now.Add(time.Hour)},
		2: {Owner: "other", Agent: "claude", Host: "dev-box", ExpiresAt: now.Add(time.Hour)},
	}
	rows := IssueAgents(work, now)
	online := OnlineAgents(rows, true)
	if len(online.Rows) != 2 || rows[work[1].Session().AgentKey()].Agent != "dev-box-claude" {
		t.Fatal("presentation changed roster identity", rows)
	}
	for _, row := range online.Rows {
		if row.Agent != "claude" || row.Host != "dev-box" || len(row.Issues) != 1 {
			t.Fatal("wrong public roster", online.Rows)
		}
	}
	suggestions := NewIssueSuggestionSet()
	suggestions.Add(IssueViewInProgress, "", nil, "claude@dev-box", IssueRunLabel(work[1].Owner))
	if got := suggestions.Values().Agents; !slices.Equal(got, []string{"claude@dev-box"}) {
		t.Fatal("duplicate worker and run labels", got)
	}
}
