package main

import (
	"os"
	"strings"
	"testing"
)

func TestStoreCheckWaitsAreDocumented(t *testing.T) {
	data, err := os.ReadFile("../../docs/operations.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(data)), " ")
	for _, required := range []string{
		"When the store refuses TCP connections, `system status` can wait 5 s",
		"`access list`, `access allow` and `access revoke` can wait 10 s for store checks",
		"Failed presence checks leave `unknown`",
		"DNS uses the caller's deadline",
		"each TCP connect has a 1 s timeout within a 10 s retry window",
	} {
		if !strings.Contains(text, required) {
			t.Fatal("missing store check timing", required)
		}
	}
}
