package api_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHoldReleaseHasOnePublicName(t *testing.T) {
	f := setup(t, nil)
	text := servedSkillText(t, f)
	if !strings.Contains(text, "release with\nrun_hold_release:") || strings.Contains(text, "run_hold_abandon") {
		t.Fatal("served repair recipe must name run_hold_release")
	}
	assertSuccess(t, rpc(f, "run_hold_release", map[string]any{"id": "11111111", "step": "test", "category": "outside-container"}))
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "run_hold_abandon", "arguments": map[string]any{"id": "11111111", "category": "outside-container"}}})
	response := request(f, "POST", "/mcp", body)
	if response.Code != 400 || !strings.Contains(response.Body.String(), `"code":-32602`) {
		t.Fatal("removed release name dispatched", response.Body.String())
	}
}
