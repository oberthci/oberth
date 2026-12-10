package gitcache

import (
	"os"
	"reflect"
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
	want := map[string]PushOptions{"oberth.run=1": {Run: true}, "oberth.resume=1": {Run: true, Resume: true}, "oberth.assist=0": {Assist: new(false)}}
	for _, option := range options {
		got, err := ParsePushOptions([]string{string(option[1])})
		expected, ok := want[string(option[1])]
		if err != nil || !ok || !reflect.DeepEqual(got, expected) {
			t.Fatalf("skill push option differs from receiver: %s %v %v", option[1:], got, err)
		}
	}
}

func TestPushAssistPreservesUnsetAndExplicitOptOut(t *testing.T) {
	for _, option := range []string{"", "oberth.assist=0", "oberth.assist=1"} {
		var options []string
		if option != "" {
			options = []string{option}
		}
		got, err := ParsePushOptions(options)
		if err != nil {
			t.Fatal(err)
		}
		if option == "" {
			if got.Assist != nil {
				t.Fatal("unset became an override", got)
			}
		} else if got.Assist == nil || *got.Assist != (option == "oberth.assist=1") {
			t.Fatal("explicit assist option was lost", option, got)
		}
	}
}
