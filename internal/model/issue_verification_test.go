package model

import (
	"testing"
	"time"
)

func TestVerificationRequiresIdentifiedPush(t *testing.T) {
	pending := Issue{State: IssueOpen, VerifyLive: true, AwaitingVerification: &IssueVerification{SHA: "abc"}}
	now := time.Unix(1, 0)
	if err := pending.VerifyRelease("confirm", "verifier", now, false); err == nil || pending.AwaitingVerification == nil {
		t.Fatal("unknown author accepted")
	}
	if err := pending.VerifyRelease("reject", "verifier", now, false); err != nil || pending.AwaitingVerification != nil || pending.ReopenedAt == nil {
		t.Fatal(pending, err)
	}
}
