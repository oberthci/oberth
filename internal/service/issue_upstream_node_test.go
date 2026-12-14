//go:build !ci_go

package service_test

import (
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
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
		if err := testwait.WriteExecutable(node, []byte("#!/bin/sh\nprintf '%s\\n' '"+tc.warning+"' >&2\nprintf '%s\\n' '"+tc.output+"'\n"), 0700); err != nil {
			t.Fatal(err)
		}
		err := browserNodeCapabilities(t.Context(), node)
		if (err == nil) != tc.ready {
			t.Fatalf("%s: node readiness=%v, want %v: %v", tc.name, err == nil, tc.ready, err)
		}
	}
}
