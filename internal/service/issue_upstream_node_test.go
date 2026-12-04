package service_test

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIssueBrowserNodeCapabilities(t *testing.T) {
	for _, tc := range []struct {
		name, output, warning string
		ready                 bool
	}{
		{"old", `{"major":20,"websocket":true}`, "", false},
		{"missing-websocket", `{"major":22,"websocket":false}`, "", false},
		{"supported", `{"major":22,"websocket":true}`, "", true},
		{"supported-with-warning", `{"major":22,"websocket":true}`, "ExperimentalWarning: WebSocket", true},
	} {
		node := filepath.Join(t.TempDir(), "node")
		if err := os.WriteFile(node, []byte("#!/bin/sh\nprintf '%s\\n' '"+tc.warning+"' >&2\nprintf '%s\\n' '"+tc.output+"'\n"), 0700); err != nil {
			t.Fatal(err)
		}
		continued := false
		t.Run(tc.name, func(t *testing.T) { requireBrowserNode(t, node); continued = true })
		if continued != tc.ready {
			t.Fatalf("%s: node readiness=%v, want %v", tc.name, continued, tc.ready)
		}
	}
}
