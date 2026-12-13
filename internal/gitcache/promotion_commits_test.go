package gitcache

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

// Exercise the exact Git wire format on every host; process confinement itself
// has its separate Linux-only contract suite.
func TestPromotionCommitRangeCherryPickAndRevert(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=Oberth", "-c", "user.email=ci@oberth.ci", "-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--initial-branch=main")
	git("commit", "--allow-empty", "-m", "fix: historical repair (#99)")
	base := git("rev-parse", "HEAD")
	git("checkout", "-b", "topic")
	git("commit", "--allow-empty", "-m", "fix: parser repair (#42)")
	original := git("rev-parse", "HEAD")
	git("checkout", "-b", "landing", base)
	git("commit", "--allow-empty", "-m", "refactor: coordinator preparation")
	git("cherry-pick", "--allow-empty", original)
	picked := git("rev-parse", "HEAD")
	if picked == original {
		t.Fatal("fixture did not change cherry-picked hash")
	}
	git("commit", "--allow-empty", "-m", "fix: another repair; see #43")
	read := func() map[string]string {
		commits, _ := promotionCommitRecords([]byte(git("log", "--max-count=1001", "--format=%H%x00%P%x00%B%x00", "HEAD", "^"+base, "--")))
		return commits
	}
	commits := read()
	ids, _ := model.PromotionCommitIssues(commits)
	if !ids[42] || ids[43] || ids[99] || commits[original] != "" || commits[picked] == "" {
		t.Fatal("wrong new range", ids, commits)
	}
	// Empty commits cannot be reverted by Git's patch machinery. This is Git's
	// canonical revert message written as a real commit for the attribution test.
	git("commit", "--allow-empty", "-m", "Revert parser repair", "-m", "This reverts commit "+picked+".")
	ids, branches := model.PromotionCommitIssues(read())
	if ids[42] || branches {
		t.Fatal("reverted work remained evidence", ids, branches)
	}
}

func TestPromotionCommitRangeOverflowDeclinesEvidence(t *testing.T) {
	record := strings.Repeat("a", 40) + "\x00" + strings.Repeat("b", 40) + "\x00fix: repair (#1)\x00\n"
	if got, _ := promotionCommitRecords([]byte(strings.Repeat(record, 1000))); len(got) != 1 {
		t.Fatal("bounded range declined")
	}
	if got, _ := promotionCommitRecords([]byte(strings.Repeat(record, 1001))); got != nil {
		t.Fatal("overflow attributed issues", got)
	}
}

func TestPromotionMergeRangeDeclinesAttributionAndRetainsReverts(t *testing.T) {
	a, b, c := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	wire := a + "\x00\x00fix: repair (#42)\x00\n" + b + "\x00" + a + "\x00Revert repair\n\nThis reverts commit " + a + ".\x00\n" + c + "\x00" + a + " " + b + "\x00merge repairs\x00\n"
	commits, reverts := promotionCommitRecords([]byte(wire))
	if commits != nil || len(reverts) != 1 || reverts[0] != a {
		t.Fatal("merge provided positive evidence or lost its negative evidence", commits, reverts)
	}
}
