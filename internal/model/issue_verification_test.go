package model

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestLiveIssueExport(t *testing.T) {
	v := Issue{Kind: IssueManual, VerifyLive: true, AwaitingVerification: &IssueVerification{SHA: "abc", Pusher: "worker"}}
	raw, err := json.Marshal(v.ExportRecord())
	if err != nil || !bytes.Contains(raw, []byte(`"verify_live":true`)) || bytes.Contains(raw, []byte("awaiting_verification")) {
		t.Fatal("expected verification policy without local delivery authority", string(raw), err)
	}
	var record IssueImportRecord
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	if got := record.Issue(IssueImportSource{}); !got.VerifyLive || got.AwaitingVerification != nil {
		t.Fatal(got)
	}
	v.VerifyLive = false
	raw, err = json.Marshal(v.ExportRecord())
	if err != nil || bytes.Contains(raw, []byte("verify_live")) {
		t.Fatal("ordinary export changed", string(raw), err)
	}
}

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
