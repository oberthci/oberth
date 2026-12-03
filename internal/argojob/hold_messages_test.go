package argojob

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestHoldFailureUsesPlainWords(t *testing.T) {
	since := time.Date(2026, 12, 3, 17, 36, 37, 0, time.FixedZone("local", 3600))
	got := holdFailureMessage(holdConfig{ttl: 3 * time.Minute}, 1, since)
	want := "oberth-hold: command exited 1; held for a fix until 16:39 UTC; an agent can release the hold\n"
	if got != want {
		t.Fatalf("hold diagnostic = %q; want %q", got, want)
	}
}

func TestHoldMessageBudgets(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		err    error
		remedy string
	}{
		{notHeld(nil), model.HoldGoneRemedy},
		{resumeRefusal("starting", "native node is Pending"), model.HoldRetryRemedy},
		{resumeRefusal(reasonResumeFinish, ""), model.HoldRetryRemedy},
		{siblingWait(), holdWaitingRemedy},
		{inPodSecretRefusal(), model.HoldAbandonRemedy},
		{resumeRefusal(ReasonResumeStart, "Workflow or hold is not live"), model.HoldAbandonRemedy},
		{resumeRefusal(ReasonResumeUnsafe, ""), model.HoldAbandonRemedy},
		{resumeRefusal(ReasonResumeChanged, ""), model.HoldAbandonRemedy},
		{resumeRefusal("result consumed", ""), model.HoldAbandonRemedy},
		{resumeRefusal("held step cannot resume", ""), model.HoldAbandonRemedy},
		{resumeRefusal("hold expired", ""), model.HoldAbandonRemedy},
		{resumeRefusal("run cannot resume", ""), model.HoldAbandonRemedy},
	} {
		p := publicerr.Classify(holdActionError(test.err))
		if err := publicerr.CheckMessage(p.Reason(), 40); err != nil {
			t.Fatal(err)
		}
		if err := publicerr.CheckMessage(p.Remedy(), 120); err != nil {
			t.Fatal(err)
		}
		if p.Remedy() != test.remedy || strings.Contains(p.Reason()+p.Remedy(), "full run") {
			t.Fatal("hold path gave the wrong remedy", p)
		}
	}
}

func TestHoldRefusalPreservesDiagnostics(t *testing.T) {
	t.Parallel()
	original := publicerr.New(publicerr.InvalidTransition, "patch digest changed", remedyResume, nil)
	original.ID, original.Detail, original.Context = "assist_patch", "digest differs", []string{"held step"}
	p := publicerr.Classify(holdActionError(original))
	if p.ID != original.ID || p.Detail != original.Detail || len(p.Context) != 1 || p.Context[0] != "held step" || p.Code() != original.Code() || p.Reason() != original.Reason() || p.Remedy() != model.HoldAbandonRemedy {
		t.Fatal("hold boundary lost public refusal metadata", p)
	}
	if holdActionError(nil) != nil {
		t.Fatal("successful hold action became a refusal")
	}
}

func TestHoldActionPreservesNonRefusalErrors(t *testing.T) {
	t.Parallel()
	for _, err := range []error{context.Canceled, context.DeadlineExceeded, errors.New("read failed"), unavailable(errors.New("API offline")), notHeld(context.Canceled), limited(), execFailure(ExecResult{}, publicerr.Unavailable, nil)} {
		if got := holdActionError(err); !errors.Is(got, err) {
			t.Fatal("non-refusal error was replaced", got, err)
		}
	}
}
