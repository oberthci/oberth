package gitcache

import (
	"fmt"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache/contracttest"
	"github.com/oberthci/oberth/internal/model"
)

func TestReceiveIssueRangeUsesRecordedTargetAndExactUpdate(t *testing.T) {
	contracttest.NativeProcess(t)
	c, err := New(t.Context(), Config{Root: t.TempDir(), Scratch: t.TempDir(), Binary: "/usr/bin/git"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	repo := t.TempDir()
	issueRangeGit(t, repo, "", "init", "--initial-branch=main")
	issueRangeGit(t, repo, "", "commit", "--allow-empty", "-m", "Base")
	early := issueRangeGit(t, repo, "", "rev-parse", "HEAD")
	issueRangeGit(t, repo, "", "commit", "--allow-empty", "-m", "Earlier work (#5)")
	base := issueRangeGit(t, repo, "", "rev-parse", "HEAD")
	issueRangeGit(t, repo, "", "checkout", "-b", "repair")
	issueRangeGit(t, repo, "", "commit", "--allow-empty", "-m", "Repair (#6) with details")
	issueRangeGit(t, repo, "", "checkout", "-b", "landing", base)
	issueRangeGit(t, repo, "", "merge", "--no-ff", "repair", "-m", "Merge (#7)")
	commit := issueRangeGit(t, repo, "", "rev-parse", "HEAD")
	request := model.CIRequest{ReceiveID: "receive", Repo: "origin/team/repo", Ref: "refs/heads/landing", ObjectSHA: commit, CommitSHA: &commit}
	event := ReceiveEvent{ID: request.ReceiveID, Repository: request.Repo, Admission: ReleaseAdmission{DefaultBranch: "refs/heads/main", SHA: early},
		Updates: []RefUpdate{{Ref: request.Ref, NewSHA: commit}}}
	ctx := c.receiveIssueContext(t.Context(), repo, Reservation{Event: event, Before: map[string]string{"refs/heads/main": base}})
	lookup := model.ReceiveIssueLookup(ctx)
	if got := lookup(ctx, request); !slices.Equal(got, []int64{6}) {
		t.Fatalf("admitted range issues = %v", got)
	}
	request.Ref = "refs/heads/other"
	if got := lookup(ctx, request); len(got) != 0 {
		t.Fatalf("out-of-receive issues = %v", got)
	}
}

// The first push to a repository has no target commit to count from.
func TestReceiveIssueRangeNeedsAKnownTarget(t *testing.T) {
	contracttest.NativeProcess(t)
	c, err := New(t.Context(), Config{Root: t.TempDir(), Scratch: t.TempDir(), Binary: "/usr/bin/git"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	repo := t.TempDir()
	issueRangeGit(t, repo, "", "init", "--initial-branch=main")
	issueRangeGit(t, repo, "", "commit", "--allow-empty", "-m", "Old work (#5)")
	commit := issueRangeGit(t, repo, "", "rev-parse", "HEAD")
	request := model.CIRequest{ReceiveID: "receive", Repo: "origin/team/repo", Ref: "refs/heads/main", ObjectSHA: commit, CommitSHA: &commit}
	event := ReceiveEvent{ID: request.ReceiveID, Repository: request.Repo, Admission: ReleaseAdmission{DefaultBranch: request.Ref},
		Updates: []RefUpdate{{Ref: request.Ref, NewSHA: commit}}}
	ctx := c.receiveIssueContext(t.Context(), repo, Reservation{Event: event})
	if got := model.ReceiveIssueLookup(ctx)(ctx, request); len(got) != 0 {
		t.Fatalf("the whole history counted as pushed work: %v", got)
	}
}

func TestReceiveIssueBaseUsesHeadAtReservation(t *testing.T) {
	early, latest := strings.Repeat("a", 40), strings.Repeat("b", 40)
	record := Reservation{Event: ReceiveEvent{Admission: ReleaseAdmission{DefaultBranch: "refs/heads/main", SHA: early}}}
	if got := receiveIssueBase(record); got != early {
		t.Fatalf("replayed receive base = %s", got)
	}
	record.Before = map[string]string{"refs/heads/main": latest}
	if got := receiveIssueBase(record); got != latest {
		t.Fatalf("queued receive base = %s", got)
	}
}

func issueRangeGit(t testing.TB, dir, input string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=Test Writer", "-c", "user.email=writer@example.invalid", "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Time the native scan performed once at receive acceptance, plus estimate
// the Git-only cost of visiting 2,000 distinct historical promotion ranges.
func BenchmarkCommitIssueRanges(b *testing.B) {
	repo := b.TempDir()
	issueRangeGit(b, repo, "", "init", "--initial-branch=main")
	issueRangeGit(b, repo, "", "commit", "--allow-empty", "-m", "Base")
	var input strings.Builder
	for i := 1; i <= 2000; i++ {
		message := fmt.Sprintf("Maintenance (#%d) done\n", i)
		fmt.Fprintf(&input, "commit refs/heads/main\nmark :%d\ncommitter Test Writer <writer@example.invalid> %d +0000\ndata %d\n%s\n", i, 1700000000+i, len(message), message)
		if i == 1 {
			input.WriteString("from refs/heads/main^0\n")
		}
		input.WriteByte('\n')
	}
	issueRangeGit(b, repo, input.String(), "fast-import", "--quiet")
	heads := strings.Fields(issueRangeGit(b, repo, "", "rev-list", "--reverse", "HEAD"))
	scan := benchmarkRangeScanner(b, repo)
	b.Run("push-200-commits", func(b *testing.B) {
		for b.Loop() {
			got := scan(b, heads[0], heads[200])
			if len(got.mentions) != 200 {
				b.Fatalf("wanted 200 issues, got %d", len(got.mentions))
			}
		}
	})
	b.Run("historical-2000-promotions", func(b *testing.B) {
		for b.Loop() {
			for i := 1; i < len(heads); i++ {
				got := scan(b, heads[i-1], heads[i])
				if len(got.mentions) != 1 {
					b.Fatalf("promotion %d: %v", i, got.mentions)
				}
			}
		}
	})
}

func benchmarkRangeScanner(b *testing.B, repo string) func(*testing.B, string, string) commitRange {
	b.Helper()
	if runtime.GOOS != "linux" {
		return func(b *testing.B, base, result string) commitRange {
			return readCommitRecords([]byte(issueRangeGit(b, repo, "", commitRangeArgs(base, result)...)))
		}
	}
	git, err := exec.LookPath("git")
	if err != nil {
		b.Fatal(err)
	}
	c, err := New(b.Context(), Config{Root: b.TempDir(), Scratch: b.TempDir(), Binary: git})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = c.Close() })
	return func(b *testing.B, base, result string) commitRange {
		evidence, err := c.readCommitRange(b.Context(), repo, base, result)
		if err != nil {
			b.Fatal(err)
		}
		return evidence
	}
}
