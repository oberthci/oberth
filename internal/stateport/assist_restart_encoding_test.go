package stateport

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAssistRestartEncodingPreservesInitialAttempt(t *testing.T) {
	change := AssistCycleChange{Operation: "resume", NativeUID: "workflow", Generation: 1}
	initial, err := json.Marshal(change)
	if err != nil || strings.Contains(string(initial), "RestartCount") {
		t.Fatal("initial attempt changed its existing encoding", string(initial), err)
	}
	change.RestartCount = 1
	restarted, err := json.Marshal(change)
	if err != nil || !strings.Contains(string(restarted), `"RestartCount":1`) {
		t.Fatal("container restart was not recorded", string(restarted), err)
	}
}
