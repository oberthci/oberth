package api_test

import (
	"os"
	"strings"
	"testing"
)

func TestSkillUsesToolTimeoutRuleAndNamesRepairTools(t *testing.T) {
	f := setup(t, nil)
	text := servedSkillText(t, f)
	for _, phrase := range []string{"With a channel", "run_hold_claim", "follow the tool answer"} {
		if !strings.Contains(text, phrase) {
			t.Errorf("skill omits %q", phrase)
		}
	}
	for _, phrase := range []string{"timed_out: call again", "never loop on a timeout", "Hosts:", "what the owner asks now", "OBERTH_AGENT"} {
		if strings.Contains(text, phrase) {
			t.Errorf("skill keeps obsolete guidance %q", phrase)
		}
	}
	for _, path := range []string{"skills/oberth-ci/SKILL.md", "skills/oberth-ci/references/observe.md", "../../docs/agents.md"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "what the owner asks now") {
			t.Errorf("%s keeps owner process", path)
		}
	}
	data, err := os.ReadFile("../../docs/agents.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "follow the tool answer") || strings.Contains(string(data), "read state after a timeout") || strings.Contains(string(data), "read state before another wait") {
		t.Fatal("guide does not use the single tool timeout rule")
	}
}
