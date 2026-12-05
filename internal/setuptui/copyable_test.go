package setuptui

import (
	"bytes"
	"strings"
	"testing"
)

func TestCopyValuesShareOneFormatterWithReview(t *testing.T) {
	for _, value := range []string{"/profile/" + strings.Repeat("long", 30), "ssh-ed25519 " + strings.Repeat("A", 100), "https://oberth.ci/" + strings.Repeat("path/", 25), "oberth repo add ssh://forge.oberth.ci/team/widget.git --upstream origin"} {
		var out bytes.Buffer
		if err := writeLine(&out, "Value: "+value); err != nil || out.String() != "Value:\n"+value+"\n" {
			t.Fatal("copy value was wrapped", out.String(), err)
		}
	}
	if CopyableLines("Prose: use complete words when explaining the next action.") != nil {
		t.Fatal("ordinary prose classified as a copy value")
	}
}

func TestEmbeddedCommandsStayWholeInEveryCopyView(t *testing.T) {
	for _, executable := range []string{"oberth", "git", "kubectl", "helm"} {
		command := executable + " inspect '" + strings.Repeat("long argument ", 12) + "value: with colon'"
		for _, text := range []string{command, "Run " + command + "; then retry.", "Next: " + command, "Warning: Run " + command + "; then retry."} {
			if CopyableLines(text) == nil {
				t.Fatal("embedded command left to prose wrapping", text)
			}
			want := text + "\n"
			if text == "Next: "+command {
				want = "Next:\n" + command + "\n"
			}
			var out bytes.Buffer
			if err := writeLine(&out, text); err != nil || out.String() != want {
				t.Fatal("command folded or split at an argument colon", text, out.String(), err)
			}
		}
	}
}
