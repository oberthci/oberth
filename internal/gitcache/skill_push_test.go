package gitcache

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestSkillPushOptionsMatchReceiver(t *testing.T) {
	paths, err := filepath.Glob("../api/skills/oberth-ci/references/*.md")
	if err != nil {
		t.Fatal(err)
	}
	var text []byte
	for _, path := range append(paths, "../api/skills/oberth-ci/SKILL.md") {
		part, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text = append(text, part...)
	}
	options := regexp.MustCompile("-o ([^\\s`;]+)(`?)").FindAllSubmatch(text, -1)
	if len(options) == 0 {
		t.Fatal("skill omits its CI push option")
	}
	want := map[string]PushOptions{"oberth.agent=lane": {Agent: "lane"}, "oberth.run=1": {Run: true}, "oberth.resume=1": {Run: true, Resume: true}, "oberth.assist=0": {Assist: new(false)}, "oberth.assist=1": {Assist: new(true)}}
	for _, option := range options {
		value := string(option[1])
		if string(option[2]) != "`" {
			value = strings.TrimSuffix(value, ".") // Unquoted prose can end a sentence.
		}
		got, err := ParsePushOptions([]string{value})
		expected, ok := want[value]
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

func TestAgentPushOptionUsesIssueLabelBoundary(t *testing.T) {
	for _, label := range []string{"lane-1", "a", "ABCDEFGHIJKLMNOPQRSTUVWX"} {
		got, err := ParsePushOptions([]string{"oberth.agent=" + label})
		if err != nil || got.Agent != label {
			t.Fatal(label, got, err)
		}
	}
	for _, options := range [][]string{{"oberth.agent="}, {"oberth.agent=two words"}, {"oberth.agent=abcdefghijklmnopqrstuvwxy"}, {"oberth.agent=lane\nforged"}, {"oberth.agent=one", "oberth.agent=two"}} {
		if _, err := ParsePushOptions(options); err == nil {
			t.Fatal("invalid agent option accepted", options)
		}
	}
}

func TestPushHostUsesIssueSessionBoundary(t *testing.T) {
	for _, host := range []string{"local", "node-1", strings.Repeat("a", 40)} {
		got, err := ParsePushOptions([]string{"oberth.agent=lane", "oberth.host=" + host})
		if err != nil || got.Agent != "lane" || got.Host != host {
			t.Fatal(got, err)
		}
	}
	for _, options := range [][]string{{"oberth.host="}, {"oberth.host=two words"}, {"oberth.host=" + strings.Repeat("a", 41)}, {"oberth.host=local\nforged"}, {"oberth.host=one", "oberth.host=two"}} {
		if _, err := ParsePushOptions(options); err == nil {
			t.Fatal("invalid host accepted", options)
		}
	}
}
