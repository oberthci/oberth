package gitcache

import (
	"os"
	"regexp"
	"testing"
)

func TestSkillPushOptionsMatchReceiver(t *testing.T) {
	text, err := os.ReadFile("../api/skills/oberth-ci/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	options := regexp.MustCompile("-o ([^\\s`;]+)").FindAllSubmatch(text, -1)
	if len(options) == 0 {
		t.Fatal("skill omits its CI push option")
	}
	for _, option := range options {
		for _, options := range [][]string{{string(option[1])}, {string(option[1]), "oberth.assist=0"}} {
			got, err := ParsePushOptions(options)
			if err != nil || !got.Run || got.Assist {
				t.Fatalf("skill patch push must start unassisted CI: %v %v %v", options, got, err)
			}
		}
	}
}
