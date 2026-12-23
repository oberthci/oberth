package service_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestRecordedConversationClaims(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "worker-one")
	peer := openBookingBridge(t, handler, false)
	call := replayClaimFrames(t, peer)
	first := createTask(t, p, "origin", "First conversation work")
	second := createTask(t, p, "origin", "Second conversation work")
	claim := func(id int64, conversation string) model.IssueLock {
		call["name"] = "issue_lock"
		call["arguments"] = map[string]any{"id": id}
		meta := call["_meta"].(map[string]any)
		meta["antigravity.google/conversation_id"] = conversation
		delete(meta, "antigravity.google/root_conversation_id")
		reply := peer.call(t, "tools/call", call)
		if reply["error"] != nil || strings.Contains(string(reply["result"]), `"isError":true`) {
			t.Fatalf("claim: %s", reply)
		}
		issue, err := p.state.Issue(t.Context(), id)
		if err != nil || issue.Lock == nil {
			t.Fatalf("claim not saved: %+v %v", issue, err)
		}
		return *issue.Lock
	}
	one := claim(first.ID, "11111111-2222-4333-8444-555555555555")
	two := claim(second.ID, "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee")
	if one.SessionRef == "" || one.SessionRef == two.SessionRef || one.Vendor != "gemini" || two.Vendor != "gemini" {
		t.Fatalf("conversation claims merged or vendor lost: %+v %+v", one, two)
	}
	renewed := claim(first.ID, "11111111-2222-4333-8444-555555555555")
	if renewed.SessionRef != one.SessionRef {
		t.Fatal("renewal changed conversation session")
	}
	peer.close(t)
	requireConversationClaimsEnded(t, p, []int64{first.ID, second.ID})
}

func replayClaimFrames(t *testing.T, peer *bookingBridge) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../client/testdata/agy-mcp-in.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var call map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var req struct {
			Method string
			ID     any
			Params map[string]any
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			t.Fatal(err)
		}
		if req.ID == nil || req.Method == "subscriptions/listen" {
			continue
		}
		if req.Method == "tools/call" {
			call = req.Params
			continue
		}
		reply := peer.call(t, req.Method, req.Params)
		if reply["error"] != nil || reply["result"] == nil {
			t.Fatalf("%s: %s", req.Method, reply)
		}
	}
	return call
}

func requireConversationClaimsEnded(t *testing.T, p *peopleFixture, ids []int64) {
	t.Helper()
	for _, id := range ids {
		issue, err := p.state.Issue(t.Context(), id)
		lock := issue.Lock
		if lock == nil {
			lock = issue.LastWorker
		}
		if err != nil || lock == nil || lock.EndedAt == nil {
			t.Fatalf("EOF did not end conversation %d: %+v %v", id, lock, err)
		}
	}
}
