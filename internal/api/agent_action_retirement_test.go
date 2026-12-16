package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

type activitySessionRecords map[string]stateport.IssueSessionRecord

func (s activitySessionRecords) LoadIssueSessions(context.Context) (map[string]stateport.IssueSessionRecord, error) {
	return s, nil
}
func (s activitySessionRecords) SaveIssueSession(_ context.Context, key string, value stateport.IssueSessionRecord, forgotten []string) error {
	for _, old := range forgotten {
		delete(s, old)
	}
	s[key] = value
	return nil
}

func TestAgentActivityPreservesDurableSessionRetirement(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	records := activitySessionRecords{}
	s := Server{config: Config{Registry: &Registry{}, Runtime: Runtime{Now: func() time.Time { return now }}}}
	s.presence = agentPresence{started: now, now: s.config.Runtime.Now, storage: records}
	caller := presenceCaller("worker", "origin")
	call := func(method, label, session string, notification bool) {
		t.Helper()
		meta := map[string]string{apicontract.ClientAgentMeta: label, apicontract.ClientHostMeta: "node"}
		if session != "" {
			meta[apicontract.LeaseSessionMeta] = session
		}
		params, _ := json.Marshal(map[string]any{"_meta": meta})
		req := rpcRequest{Method: method, ID: json.RawMessage(`1`), Params: params}
		if notification {
			req.ID = nil
		}
		if _, err := s.rpcCaller(t.Context(), req, caller); err != nil {
			t.Fatal(err)
		}
	}
	call("ping", "earlier", "earlier-bridge-0001", false)
	now = now.Add(time.Minute)
	call(apicontract.SessionEndMethod, "earlier", "earlier-bridge-0001", true)
	now = now.Add(presenceRetention + time.Second)
	call("ping", "observer", "", false)
	call("ping", "current", "current-bridge-0001", false)
	if len(records) != 1 {
		t.Fatalf("retired durable session was not deleted: records=%d, want 1", len(records))
	}
}
