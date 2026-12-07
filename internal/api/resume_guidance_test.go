package api_test

import (
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestHoldDetailsSharedMirrorRemedy(t *testing.T) {
	raw, err := os.ReadFile("skills/oberth-ci/references/hold-details.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(raw)), " ")
	remedy := "mount shared storage readOnly: true or copy it to a per-Pod emptyDir."
	if !strings.Contains(text, `For "shared mirror", `+remedy) || len(remedy) > 120 {
		t.Fatal("shared mirror refusal lacks a bounded author remedy")
	}
}

func TestAssistPatchReviewBeforeCommit(t *testing.T) {
	f := setup(t, nil)
	checkPatchReviewGuidance(t, servedSkillText(t, f))
	// Entry points route to these rules instead of repeating them in every file.
	for _, path := range []string{
		"../../agent/skills/oberth/references/cli.md",
		"../../docs/operations.md",
	} {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Run(path, func(t *testing.T) { checkPatchReviewGuidance(t, string(text)) })
	}
}

func checkPatchReviewGuidance(t *testing.T, text string) {
	t.Helper()
	text = strings.ToLower(strings.Join(strings.Fields(text), " "))
	for _, phrase := range []string{
		"fix in the held step", "repeat", "never commit or push between live fixes",
		"complete combined patch", "last hold before final resume", "base_commit",
		"sha256 against the final run_get patch_digest",
		"show the complete patch to the person for review before committing",
		"make one fix commit", "-o oberth.run=1",
		"fresh unassisted rf", "a green run with assist available but unused promotes directly",
		"attempted interventions, including no-exec resume and unknown dispatch",
		"revert the binary change before release",
		"never print secrets, credential files or the environment during assistance",
	} {
		if !strings.Contains(text, phrase) {
			t.Errorf("patch review guidance omitted %q", phrase)
		}
	}
	review := strings.Index(text, "show the complete patch to the person")
	commit := strings.Index(text, "make one fix commit")
	if review < 0 || commit < review {
		t.Error("person review must precede the one commit")
	}
	for _, old := range []string{
		`mode:"in-pod"`, "push the fix, then release", "committed parked f ->",
		"installs f's full", "full tracked checkout", "r1 is final at handoff",
		"rerunning marker", "after handoff", "serial same-pod flow",
	} {
		if strings.Contains(text, old) {
			t.Errorf("old live-hold pushed-commit instruction retained: %q", old)
		}
	}
}

func TestSamePodGuidanceRetainsEnablementAndEvidence(t *testing.T) {
	f := setup(t, nil)
	text := strings.Join(strings.Fields(servedSkillText(t, f)), " ")
	for _, phrase := range []string{
		`mode:"retry"`, "assist and secret-route guards",
		"Native deadlines keep counting", "outputs.result", "No observer, form, retry advice",
		"never evidence", "Do not request RF without that consent",
		`run_resume {"id":"11111111","step":"test","pod_uid":"pod-uid","hold_generation":1}`,
		"Patch reads require the same current authority as run_hold_exec",
		"including headers and page boundaries", "never mix snapshots or use a partial patch",
		"Sealed patch bytes survive server restart in private, bounded checkpoints until collection or native loss",
		"Missing or corrupt bytes refuse", "Keep the local copy before resuming",
		"A refusal after acceptance counts zero when no rerun was dispatched",
		"refused after accept, no dispatch", "hold-report warning in run_get detail",
		"evidence settling and patch cleanup continue",
	} {
		if !strings.Contains(text, phrase) {
			t.Error("resume guidance omitted guard", phrase)
		}
	}
	if !admissioncontract.AssistEnabled || !strings.Contains(text, "Held-step assistance is enabled for eligible branch runs by default") {
		t.Fatal("skill does not describe the enabled release")
	}
	if strings.Contains(text, "automatically run_rerun") {
		t.Fatal("guidance created implicit work")
	}
}
