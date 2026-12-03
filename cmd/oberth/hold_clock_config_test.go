package main

import (
	"encoding/json"
	"testing"
)

func TestAssistConfigRejectsTTLAboveHelperLimit(t *testing.T) {
	for _, seconds := range []int{14400, 14401} {
		var config map[string]any
		if err := json.Unmarshal(validConfig(), &config); err != nil {
			t.Fatal(err)
		}
		config["assist"].(map[string]any)["ttl_seconds"] = seconds
		body, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		_, err = decodeConfig(body)
		if (err == nil) != (seconds == 14400) {
			t.Fatal("server and helper disagree on TTL", seconds, err)
		}
	}
}
