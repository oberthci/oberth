package app

import (
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPermanentReplayRefusalNeverOffersUnchangedRerun(t *testing.T) {
	for _, replay := range []bool{false, true} {
		var a acceptance
		var problems PushRefusal
		e := refusal("missing", nil)
		if err := a.problem(&problems, Request{RunID: "rejected"}, e, replay); err != nil {
			t.Fatal(err)
		}
		if !replay {
			if len(problems.Problems) != 1 || len(a.Runs) != 0 {
				t.Fatal("fresh refusal acquired replay effects", a, problems)
			}
			continue
		}
		if len(a.Runs) != 1 || a.Runs[0].Rejected.Failure.Class != stepmodel.FailureAuthor || a.Runs[0].Rejected.Failure.Retry.Action != stepmodel.RetryNone {
			t.Fatalf("permanent admission offers an unchanged rerun: %+v", a.Runs)
		}
	}
	var a acceptance
	e := refusal("unavailable", errors.New("private cause"))
	if err := a.problem(&PushRefusal{}, Request{RunID: "pending"}, e, true); !errors.Is(err, e) || len(a.Runs) != 0 {
		t.Fatal("temporary replay refusal became a permanent rejection", err)
	}
}

func TestAdmissionWrapperKeepsPublicCause(t *testing.T) {
	cause := publicerr.New(publicerr.Forbidden, "Workflow policy denies this step.", "Ask the operator to allow the workflow policy, then submit again.", errors.New("private-SENTINEL"))
	for _, code := range []string{"unavailable", "decision", "read", "create"} {
		e := refusal(code, cause)
		p := publicerr.Classify(e)
		if p.Code() != cause.Code() || p.Reason() != cause.Reason() || p.Remedy() != cause.Remedy() || e.Reason() != cause.Reason() || e.Remedy() != cause.Remedy() || !errors.Is(e, cause) {
			t.Fatalf("%s hides the public cause: %v", code, p)
		}
	}
	for code, message := range messages() {
		e := &Refusal{Code: code}
		if e.Reason() != message.reason || e.Remedy() != message.remedy {
			t.Fatal("an uncaused refusal changed", code)
		}
	}
}

func TestAdmissionStatusKeepsFortyCharacterBound(t *testing.T) {
	cause := publicerr.New(publicerr.Forbidden, "Workflow policy requires an installation administrator for this operation.", "Ask the operator to authorize this workflow.", nil)
	e := refusal("unavailable", cause)
	if publicerr.CheckMessage(e.Reason(), 40) != nil || e.Reason() != messages()[e.Code].reason || publicerr.Classify(e).Reason() != cause.Reason() {
		t.Fatal("status lost its bound or refusal lost its complete cause", e.Reason(), e)
	}
}
