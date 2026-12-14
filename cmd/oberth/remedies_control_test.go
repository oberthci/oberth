package main

import (
	"strings"
	"testing"
)

func TestRemedyFlagRemovalControl(t *testing.T) {
	t.Parallel()
	catalogue := remedyCatalogue()
	if output, err := checkRemedyContract(t, catalogue); err != nil {
		t.Fatalf("real command contract: %v\n%s", err, output)
	}
	for _, name := range []string{"install", "upgrade", "rollback"} {
		flags := catalogue[name].Flags
		flags["--dry-ran"] = flags["--dry-run"]
		delete(flags, "--dry-run")
	}
	output, err := checkRemedyContract(t, catalogue)
	if err == nil || !strings.Contains(string(output), "unknown flag --dry-run") || !strings.Contains(string(output), "docs/") {
		t.Fatalf("renaming a real flag must fail the contract on a documented command: %v\n%s", err, output)
	}
}
