package api_test

import (
	"os"
	"strings"
	"testing"
)

func TestCLIRepairFactsAgreeWithMergedContracts(t *testing.T) {
	raw, err := os.ReadFile("../../agent/skills/oberth/references/cli.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(raw)), " ")
	for _, stale := range []string{"until collection/native loss", "pre-patch checkouts qualify if they pass"} {
		if strings.Contains(text, stale) {
			t.Errorf("CLI fallback contradicts merged patch contract: %s", stale)
		}
	}
	for _, fact := range []string{"24h after finish", "across collection/native loss", "old checkouts do not validate the final patch"} {
		if !strings.Contains(text, fact) {
			t.Errorf("CLI fallback omits merged patch contract: %s", fact)
		}
	}
}
