package gitcache

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/boundedio"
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

func promotionCommitRecords(data []byte) (map[string]string, []string) {
	evidence := readCommitRecords(data)
	return evidence.strict, evidence.reverts
}

func readCommitRecords(data []byte) commitRange {
	scan := newCommitRangeScan()
	_, _ = scan.Write(data)
	evidence, err := scan.result()
	if err != nil {
		return commitRange{}
	}
	return evidence
}

func TestPromotionWideMentionsSurviveStrictOutputLimit(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	record := a + "\x00\x00maintenance (#1)\x00\n"
	evidence := readCommitRecords([]byte(strings.Repeat(record, 1000) + b + "\x00" + a + "\x00maintenance (#2)\x00"))
	if evidence.strict != nil || !slices.Equal(evidence.mentions, []int64{1, 2}) {
		t.Fatalf("range over the strict commit count yielded mentions %v", evidence.mentions)
	}
}

func TestCommitRangeStopsAtFourMiB(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	prefix := a + "\x00\x00maintenance (#1)\n\n"
	const limit = 4 << 20
	payload := prefix + strings.Repeat("x", limit-len(prefix)+1) + "\x00\n" +
		b + "\x00" + a + "\x00maintenance (#2)\x00"
	scan := newCommitRangeScan()
	for start := 0; start < limit; start += 8192 {
		chunk := payload[start : start+8192]
		if n, err := scan.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("read at %d: %d bytes, %v", start, n, err)
		}
	}
	n, err := scan.Write([]byte(payload[limit:]))
	var overflow *boundedio.LimitError
	if scan.size != limit || n != 0 || !errors.As(err, &overflow) || overflow.Limit != limit {
		t.Fatalf("oversized range: retained %d of %d bytes, last write accepted %d bytes with error %v", scan.size, limit, n, err)
	}
}

func TestPromotionDisplayAndReleaseOfExactDiscardingMerge(t *testing.T) {
	dir := t.TempDir()
	issueRangeGit(t, dir, "", "init", "--initial-branch=main")
	issueRangeGit(t, dir, "", "commit", "--allow-empty", "-m", "Base")
	base := issueRangeGit(t, dir, "", "rev-parse", "HEAD")
	issueRangeGit(t, dir, "", "checkout", "-b", "repair")
	if err := os.WriteFile(filepath.Join(dir, "repair"), []byte("repair\n"), 0600); err != nil {
		t.Fatal(err)
	}
	issueRangeGit(t, dir, "", "add", "repair")
	issueRangeGit(t, dir, "", "commit", "-m", "fix: repair (#42)")
	issueRangeGit(t, dir, "", "checkout", "main")
	issueRangeGit(t, dir, "", "merge", "--no-ff", "-s", "ours", "repair", "-m", "Leave repair out (#43)")
	result := issueRangeGit(t, dir, "", "rev-parse", "HEAD")
	resultTree := issueRangeGit(t, dir, "", "rev-parse", result+"^{tree}")
	if resultTree != issueRangeGit(t, dir, "", "rev-parse", base+"^{tree}") {
		t.Fatal("merge changed the tree")
	}
	evidence := readCommitRecords([]byte(issueRangeGit(t, dir, "", commitRangeArgs(base, result)...)))
	if !slices.Equal(evidence.mentions, []int64{42}) || evidence.strict != nil {
		t.Fatalf("discarding merge evidence: %+v", evidence)
	}
	p := model.Promotion{ID: "landing", Repo: "origin/team/repo", Status: model.PromotionPassed, BaseSHA: base,
		TargetRef: "refs/heads/main", ResultSHA: result, MentionedIssueIDs: evidence.mentions, Commits: evidence.strict}
	p.RecordIssueCommits()
	if got := model.PromotionReleaseIssues([]model.Promotion{p}, p.Repo, result); len(got) != 0 {
		t.Fatalf("release of the exact result attributed the discarded repair: %v", got)
	}
}

func TestCommitRangeResultDeclinesOverflow(t *testing.T) {
	record := strings.Repeat("a", 40) + "\x00\x00fix: repair (#42)\x00\n"
	scan := newCommitRangeScan()
	if _, err := scan.Write([]byte(record)); err != nil {
		t.Fatal(err)
	}
	if _, err := scan.Write(make([]byte, maxCommitRangeBytes)); err == nil {
		t.Fatal("oversized write accepted")
	}
	evidence, err := scan.result()
	var overflow *boundedio.LimitError
	if !errors.As(err, &overflow) || overflow.Limit != maxCommitRangeBytes {
		t.Fatalf("result lost overflow: %v", err)
	}
	if len(evidence.strict) != 0 || len(evidence.mentions) != 0 || len(evidence.reverts) != 0 {
		t.Fatalf("overflow result retained partial evidence: %+v", evidence)
	}
}
