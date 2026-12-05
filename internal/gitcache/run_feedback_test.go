package gitcache

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestRunFeedbackCoversEachRefWithoutTruncation(t *testing.T) {
	longRef := "refs/heads/" + strings.Repeat("long-", 100) + "'$(value)"
	updates := []RefUpdate{{Ref: "refs/heads/one"}, {Ref: longRef}}
	line := "refs/heads/one r1: run started."
	got := completeRunFeedback("origin/team/widget", []string{line}, updates, []string{updates[0].Ref})
	want := longRef + ": run result is pending. " + publicerr.RunListCommand("origin/team/widget", longRef)
	if len(got) != 2 || got[0] != line || got[1] != want {
		t.Fatal(got)
	}
	reason, _, _ := strings.Cut(strings.TrimPrefix(got[1], longRef+": "), ". ")
	if err := publicerr.CheckMessage(reason, 40); err != nil {
		t.Fatal(err)
	}
	if repeated := completeRunFeedback("origin/team/widget", got, updates, []string{updates[0].Ref, longRef}); len(repeated) != 2 {
		t.Fatal("duplicated a result", repeated)
	}
}

func TestRunFeedbackDoesNotInferRefsFromDisplayText(t *testing.T) {
	updates := []RefUpdate{{Ref: "refs/heads/one"}, {Ref: "refs/heads/two"}}
	lines := []string{"refs/heads/two: text inside an unrelated advisory"}
	got := completeRunFeedback("origin/other/project", lines, updates, []string{"refs/heads/one"})
	if len(got) != 2 || !strings.Contains(got[1], "--repo 'origin/other/project' --ref 'refs/heads/two'") {
		t.Fatal(got)
	}
}
