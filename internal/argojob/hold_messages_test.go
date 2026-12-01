package argojob

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestHoldMessageBudgets(t *testing.T) {
	t.Parallel()
	for _, err := range []error{
		notHeld(nil), limited(),
		execFailure(ExecResult{}, publicerr.InvalidInput, nil),
		execFailure(ExecResult{}, publicerr.Unavailable, nil),
		inPodSecretRefusal(),
		resumeRefusal(ReasonResumeStart, ""),
		resumeRefusal(ReasonResumeUnsafe, ""),
		resumeRefusal(ReasonResumeChanged, ""),
		resumeRefusal(reasonResumeFinish, ""),
		resumeRefusal("held result cannot resume", ""),
		resumeRefusal("hold expired", ""),
		publicerr.New(publicerr.Unavailable, "fix dispatch unknown", "Read the current hold before explicitly requesting another fix.", nil),
	} {
		p := publicerr.Classify(holdActionError(err))
		if err := publicerr.CheckMessage(p.Reason(), 40); err != nil {
			t.Fatal(err)
		}
		if err := publicerr.CheckMessage(p.Remedy(), 120); err != nil {
			t.Fatal(err)
		}
		if p.Remedy() != holdRemedy || strings.Contains(p.Reason()+p.Remedy(), "full run") {
			t.Fatal("hold path gave terminal-retry advice", p)
		}
	}
}

func TestHoldRefusalPreservesDiagnostics(t *testing.T) {
	t.Parallel()
	original := publicerr.New(publicerr.InvalidTransition, "patch digest changed", remedyResume, nil)
	original.ID, original.Detail, original.Context = "assist_patch", "digest differs", []string{"held step"}
	p := publicerr.Classify(holdActionError(original))
	if p.ID != original.ID || p.Detail != original.Detail || len(p.Context) != 1 || p.Context[0] != "held step" || p.Code() != original.Code() || p.Reason() != original.Reason() || p.Remedy() != holdRemedy {
		t.Fatal("hold boundary lost public refusal metadata", p)
	}
	if holdActionError(nil) != nil {
		t.Fatal("successful hold action became a refusal")
	}
}
