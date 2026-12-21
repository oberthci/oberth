package argojob

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestHoldFailureUsesPlainWords(t *testing.T) {
	got := holdFailureMessage(1)
	want := "oberth-hold: command exited 1; held for a fix: repair here and resume, or release\n"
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
		{retryHoldRefusal("starting", "native node is Pending"), model.HoldRetryRemedy},
		{resumeFinishing(""), remedyResumeWait},
		{siblingWait(true), holdWaitingRemedy},
		{inPodSecretRefusal(), model.HoldAbandonRemedy},
		{resumeRefusal(ReasonResumeStart, "Workflow or hold is not live"), model.HoldAbandonRemedy},
		{resumeRefusal(ReasonResumeUnsafe, ""), model.HoldAbandonRemedy},
		{resumeRefusal(ReasonResumeChanged, ""), model.HoldAbandonRemedy},
		{resumeRefusal("result consumed", ""), model.HoldAbandonRemedy},
		{resumeRefusal("held step cannot resume", ""), model.HoldAbandonRemedy},
		{resumeRefusal("hold expired", ""), model.HoldAbandonRemedy},
		{resumeRefusal("native deadline too soon", ""), model.HoldAbandonRemedy},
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

func TestHoldRecoveryDoesNotFollowDiagnosticText(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ reason, detail string }{
		{holdReason, ""},
		{"starting", "native node is Pending"},
		{reasonResumeFinish, ""},
		{ReasonResumeStart, "held attempt changed"},
		{ReasonResumeStart, "Pod is being deleted"},
		{"resume after 1 active step", holdWaitingDetail},
	} {
		t.Run(test.reason+test.detail, func(t *testing.T) {
			err := publicerr.New(publicerr.InvalidTransition, test.reason, remedyResume, nil)
			err.Detail = test.detail
			if holdWaiting(err) || publicerr.Classify(holdActionError(err)).Remedy() != model.HoldAbandonRemedy {
				t.Fatal("diagnostic text selected hold recovery", err)
			}
		})
	}
}

func TestHoldRecoverySurvivesRewordingAndWrapping(t *testing.T) {
	t.Parallel()
	// A retry keeps the remedy its source chose; gone and sibling-wait holds
	// replace whatever remedy the refusing check carried.
	for _, test := range []struct {
		kind           holdRecovery
		source, remedy string
	}{
		{holdRetry, model.HoldRetryRemedy, model.HoldRetryRemedy},
		{holdRetry, remedyResumeWait, remedyResumeWait},
		{holdGone, remedyResume, model.HoldGoneRemedy},
		{holdSiblingWait, remedyResume, holdWaitingRemedy},
	} {
		original := publicerr.New(publicerr.InvalidTransition, "Reworded refusal", test.source, nil)
		original.ID, original.Detail, original.Context = "diagnostic", "Reworded detail", []string{"held step"}
		err := fmt.Errorf("native check: %w", &holdRecoveryError{original, test.kind})
		p := publicerr.Classify(holdActionError(err))
		if p.Reason() != original.Reason() || p.Remedy() != test.remedy || p.ID != original.ID || p.Detail != original.Detail || len(p.Context) != 1 || p.Context[0] != "held step" || holdWaiting(err) != (test.kind == holdSiblingWait) {
			t.Fatal("rewording or wrapping changed recovery", p)
		}
	}
}

// Both blocks name the action for this hold and read whole in any display.
func TestBlockedHoldRefusalsReadWhole(t *testing.T) {
	t.Parallel()
	const deadlineFix = " remain before the native deadline; push the fix in a commit, with a longer activeDeadlineSeconds if needed."
	for _, test := range []struct {
		err                    error
		reason, remedy, detail string
	}{
		{inPodSecretRefusal(), "secret step follows", model.HoldAbandonRemedy, "A secret step runs after this one; push the fix in a commit for a full run."},
		{nativeDeadlineRefusal(1900), "native deadline too soon", "Release hold; increase run or step deadline before a new push; assist TTL cannot extend it.", "Only 2 s" + deadlineFix},
		{nativeDeadlineRefusal(119000), "native deadline too soon", "Release hold; increase run or step deadline before a new push; assist TTL cannot extend it.", "Only 119 s" + deadlineFix},
		{nativeDeadlineRefusal(150000), "native deadline too soon", "Release hold; increase run or step deadline before a new push; assist TTL cannot extend it.", "Only 2 min" + deadlineFix},
	} {
		p := publicerr.Classify(holdActionError(test.err))
		if p.Reason() != test.reason || p.Remedy() != test.remedy || p.Detail != test.detail || holdListingReason(test.err) != test.reason {
			t.Fatalf("refusal changed: %q / %q / %q", p.Reason(), p.Remedy(), p.Detail)
		}
		for _, check := range []error{publicerr.CheckMessage(p.Reason(), 40), publicerr.CheckMessage(p.Remedy(), 120), publicerr.CheckMessage(p.Detail, 120)} {
			if check != nil {
				t.Fatal("refusal does not read whole", p.Detail, check)
			}
		}
	}
}

func TestFixResumeRefusalsNameNextAction(t *testing.T) {
	for _, tc := range []struct {
		err            error
		reason, remedy string
	}{
		{inPodSecretRefusal(), "secret step follows", model.HoldAbandonRemedy},
		{nativeDeadlineRefusal(133000), "native deadline too soon", "Release hold; increase run or step deadline before a new push; assist TTL cannot extend it."},
	} {
		var h model.LiveHold
		holdAvailability(&h, tc.err)
		p := publicerr.Classify(holdActionError(tc.err))
		if h.Actionable || h.Reason != tc.reason || h.Remedy != tc.remedy || p.Remedy() != tc.remedy {
			t.Fatalf("lost next action: %+v / %v", h, p)
		}
		if publicerr.CheckMessage(p.Reason(), 80) != nil || publicerr.CheckMessage(p.Remedy(), 120) != nil {
			t.Fatal("refusal exceeds whole-message budget", p)
		}
	}
}
