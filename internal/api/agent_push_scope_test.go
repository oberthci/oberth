package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
)

func TestAgentPushActivityRetainsDisjointCredentialScopes(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(map[bool]string{false: "forward", true: "reverse"}[reverse], func(t *testing.T) {
			checkAgentPushScopes(t, reverse)
		})
	}
}

func checkAgentPushScopes(t *testing.T, reverse bool) {
	t.Helper()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := Server{config: Config{Runtime: Runtime{Now: func() time.Time { return now }}}}
	s.presence.now = s.config.Runtime.Now
	visible := presenceCaller("worker", "origin").Actor
	visible.AuthMethod, visible.Fingerprint = "ssh", "visible-key"
	hidden := visible.Clone()
	hidden.Fingerprint, hidden.Scope = "hidden-key", []string{"private"}
	keys := []actor.Actor{visible, hidden}
	if reverse {
		keys[0], keys[1] = keys[1], keys[0]
	}
	observed := map[string]time.Time{}
	for _, who := range []actor.Actor{keys[0], keys[1], keys[0]} {
		s.ObservePush(who, "lane", "node")
		observed[who.Fingerprint] = now
		now = now.Add(time.Minute)
		for _, viewer := range keys {
			raw := agentObservationJSON(t, &s.presence, viewer, now)
			assertAgentPushObservation(t, raw, observed[viewer.Fingerprint])
		}
	}
}

func assertAgentPushObservation(t *testing.T, raw []byte, at time.Time) {
	t.Helper()
	for _, secret := range []string{"visible-key", "hidden-key", "fingerprint", "credential"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("push action leaked credential data: %s", raw)
		}
	}
	var rows map[string]model.OnlineAgent
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	row := rows[(model.IssueSession{Owner: "worker", Agent: "lane", Host: "node"}).AgentKey()]
	if row.State != "gone" || at.IsZero() && row.LastAction != nil {
		t.Fatal("push changed connection state or crossed scopes", row)
	}
	if !at.IsZero() && (row.LastAction == nil || row.LastAction.Operation != "git push" || !row.LastAction.At.Equal(at)) {
		t.Fatal("push lost or changed scoped activity", row)
	}
}
