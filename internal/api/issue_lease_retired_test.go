package api

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/model"
	"testing"
	"time"
)

func TestReviewEndedGenerationRetainsEndTime(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := start.Add(3 * time.Hour)
	p := agentPresence{started: start, now: func() time.Time { return now }}
	req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)}
	c := presenceCaller("holder", "origin")
	original := p.testSession(t, req, c, now)
	want := now.Add(model.IssueLeaseDuration + sessionActivityInterval)
	now = want.Add(time.Minute)
	before := p.Ended(original)
	if before == nil || !before.Equal(want) {
		t.Fatal("idle end was not correctly observed before resume", before)
	}
	p.testSession(t, req, c, now)
	after := p.Ended(original)
	if after == nil || !after.Equal(want) {
		t.Fatalf("resume changed ended time from %v to %v (server started %v)", before, after, start)
	}
}

func TestIssueLeaseRetiredObservationCacheIsBounded(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := agentPresence{started: now, now: func() time.Time { return now }}
	req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001"}}`)}
	c := presenceCaller("holder", "origin")
	var latest string
	var end time.Time
	for range presenceLimit + 2 {
		latest = p.testSession(t, req, c, now)
		end = now.Add(model.IssueLeaseDuration + sessionActivityInterval)
		now = end.Add(time.Minute)
	}
	p.testSession(t, req, c, now)
	if len(p.retired) != presenceLimit || len(p.sessions) != 1 {
		t.Fatal("retired observations grew beyond bound", len(p.retired), len(p.sessions))
	}
	if got := p.Ended(latest); got == nil || !got.Equal(end) {
		t.Fatal("recent retired generation lost its end", got, end)
	}
}
