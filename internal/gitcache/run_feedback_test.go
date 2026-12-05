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
	got := completeRunFeedback([]string{line}, updates)
	want := longRef + ": run result is pending. " + publicerr.RunListCommand(longRef)
	if len(got) != 2 || got[0] != line || got[1] != want {
		t.Fatal(got)
	}
	reason, _, _ := strings.Cut(strings.TrimPrefix(got[1], longRef+": "), ". ")
	if err := publicerr.CheckMessage(reason, 40); err != nil {
		t.Fatal(err)
	}
	if repeated := completeRunFeedback(got, updates); len(repeated) != 2 {
		t.Fatal("duplicated a result", repeated)
	}
}
