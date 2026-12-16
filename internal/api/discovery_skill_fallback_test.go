package api_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDiscoverySkillResourceFallbackWithoutHostApproval(t *testing.T) {
	f := setup(t, nil)
	var wire struct{ Result struct{ Instructions string } }
	response := discover(f)
	assertSuccess(t, response)
	if err := json.Unmarshal(response.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	instructions := wire.Result.Instructions
	const fallback = "If your host has no skill approval, read the resource and follow its instructions."
	if strings.Count(instructions, fallback) != 1 {
		t.Fatal("discovery lacks one resource fallback sentence", instructions)
	}
	for _, word := range []string{"claude", "codex", "gemini", "anthropic", "openai", "chatgpt", "host floor", "use the cli", "use cli", "standalone cli"} {
		if strings.Contains(strings.ToLower(instructions), word) {
			t.Fatalf("discovery names a host or diverts connected tools: %q", word)
		}
	}
	entry := skillManifest(t, f)
	if !strings.Contains(instructions, entry.URI) || !strings.Contains(readSkillText(t, f, entry.URI), "## Fix-resume") {
		t.Fatal("resource fallback does not resolve the served CI skill")
	}
	checkNoSkillMutations(t, f)
}
