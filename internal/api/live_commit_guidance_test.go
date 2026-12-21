package api_test

import (
	"os"
	"strings"
	"testing"
)

func TestLiveCommitGuidanceNamesParkedPushAndResume(t *testing.T) {
	t.Run("served skill", func(t *testing.T) {
		f := setup(t, nil)
		uri := strings.TrimSuffix(skillManifest(t, f).URI, "SKILL.md")
		text := readSkillText(t, f, uri+"references/fix-resume.md")
		requireGuidance(t, strings.Join(strings.Fields(text), " "), "Commit, push without a run", "park-on-push key",
			"resume with "+"`"+`"commit":"<full-sha>"`+"`", "descendant on the original branch", "Omit patch and from_step",
			"A patch in the hold or a pushed commit makes the run assisted.",
			"Neither the run commit nor the fix commit earns promotion or release evidence.")
	})
	t.Run("operations", func(t *testing.T) {
		data, err := os.ReadFile("../../docs/operations.md")
		if err != nil {
			t.Fatal(err)
		}
		requireGuidance(t, strings.Join(strings.Fields(string(data)), " "), "Commit in your checkout", "push without a run",
			"git push oberth HEAD:refs/heads/<run-branch>", "oberth run resume <run> <commit> --step",
			"held step sees the fix at HEAD", "Omit patch and from_step")
	})
}

func TestOberthRepairBoundaryReference(t *testing.T) {
	data, err := os.ReadFile("skills/oberth-ci/references/fix-resume.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Edits under .oberth/ cannot be resumed, even by reviewed commit: admission stays frozen.") || len(data) > 3228 {
		t.Fatal("repair boundary absent or over budget")
	}
}
