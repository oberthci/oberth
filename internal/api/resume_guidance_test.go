package api_test

import (
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestHoldDetailsSharedStorageRemedy(t *testing.T) {
	raw, err := os.ReadFile("skills/oberth-ci/references/hold-details.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(raw)), " ")
	remedy := "mount it read-only (readOnly: true) or use a per-run claim."
	if !strings.Contains(text, `For "shared storage", `+remedy) {
		t.Fatal("shared storage refusal lacks an author remedy")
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
		"fix live in the held step", "repeat", "push without a run",
		"complete combined patch", "last hold before final resume", "base_commit",
		"sha256 against the final run_get patch_digest",
		"show the complete patch to the person for review before committing",
		"make one fix commit", "-o oberth.run=1",
		"push unassisted", "assist opt-in with all steps passing and no interventions stays ordinary evidence",
		"attempted interventions, including no-exec resume and unknown dispatch",
		"binary files use the same path and size checks",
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
		`mode:"in-pod"`, "never commit or push between live fixes", "push the fix, then release", "committed parked f ->",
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
		"An assisted run is never promotion evidence.", "Do not request RF without that consent",
		`run_resume {"id":"11111111","step":"test","pod_uid":"pod-uid","hold_generation":1}`,
		"Patch reads require the same current authority as run_hold_exec",
		"including headers and page boundaries", "never mix snapshots or use a partial patch",
		"Sealed patches stay in private, bounded checkpoints for 24 hours after finish, across collection, native loss and restart.",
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

func TestResumeFromStepGuidance(t *testing.T) {
	raw, err := os.ReadFile("skills/oberth-ci/references/fix-resume.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, phrase := range []string{"from_step", "from_steps", "earliest affected", "push a fresh build", "armed upstream plan path", "fresh Pods", "combined patch", "unrelated passes stay", "Cleanup waits up to 5s", "no retry starts on its own"} {
		if !strings.Contains(string(raw), phrase) {
			t.Error("upstream guidance omitted", phrase)
		}
	}
}

func TestPatchOnlyGuidance(t *testing.T) {
	raw, err := os.ReadFile("skills/oberth-ci/references/hold-details.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(raw)), " ")
	for _, phrase := range []string{"no exec or filesystem export", "Only submitted edits enter run_patch", "Pod/sidecars/mounts/run claims stay allocated", "CPU/memory/storage charges continue", "No extra claim/cache copy", "Max 1 MiB JSON-RPC request with escaping/metadata", "Overlay:"} {
		if !strings.Contains(text, phrase) {
			t.Fatal("missing patch-only boundary or cost", phrase)
		}
	}
}

func TestResumeGuidanceFollowsEligibility(t *testing.T) {
	for _, path := range []string{"skills/oberth-ci/SKILL.md", "skills/oberth-ci/references/retry.md"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(raw)), " ")
		phrases := []string{"server's resume advice", "Otherwise", "oberth.run=1"}
		if strings.HasSuffix(path, "SKILL.md") {
			phrases = []string{"Follow the server's next line", "only when the next line names run_resume or oberth.resume=1"}
		}
		for _, phrase := range phrases {
			if !strings.Contains(text, phrase) {
				t.Errorf("%s omits %q", path, phrase)
			}
		}
		for _, old := range []string{"Fix failures locally; commit and push with", "commit/push consent and push with", "For a terminal failed run, fix, commit and after consent push with"} {
			if strings.Contains(text, old) {
				t.Errorf("%s retains unconditional resume instruction %q", path, old)
			}
		}
	}
	raw, err := os.ReadFile("skills/oberth-ci/references/retry.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, phrase := range []string{"latest", "non-default", "available", "allowed", "after the midpoint", "unstarted steps", "full-run fallback", "run_resume"} {
		if !strings.Contains(string(raw), phrase) {
			t.Error("retry guidance omits", phrase)
		}
	}
}
