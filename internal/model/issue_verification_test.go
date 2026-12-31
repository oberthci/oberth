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

func TestFirstLiveReleaseAfterOpening(t *testing.T) {
	opened := time.Unix(100, 0)
	v := Issue{Repo: "origin/team/project", Branch: "refs/heads/fix", CreatedAt: opened, VerifyLive: true}
	pub := Publication{Repo: v.Repo, Status: PublicationDelivered, Release: &ReleaseReceipt{Tag: "v1", CommitSHA: "head"}}
	later := pub
	later.UpdatedAt = opened.Add(time.Hour)
	later.Release = &ReleaseReceipt{Tag: "v2", CommitSHA: "head"}
	for _, at := range []time.Time{{}, opened.Add(-time.Hour), opened} {
		pub.UpdatedAt = at
		if ok, err := v.LinkRelease(nil, []Publication{later, pub}, "head"); ok || err == nil || v.ReleasedIn != "" {
			t.Fatal("later publication revived ineligible fix", at, v.ReleasedIn, err)
		}
	}
	v.ReopenedAt = new(opened.Add(2 * time.Hour))
	if ok, err := v.LinkRelease(nil, []Publication{later}, "head"); ok || err == nil {
		t.Fatal("linked a delivery from before reopening", err)
	}
	later.UpdatedAt = v.ReopenedAt.Add(time.Second)
	if ok, err := v.LinkRelease(nil, []Publication{later}, "head"); !ok || err != nil || v.ReleasedIn != "v2" {
		t.Fatal("fresh delivery refused", v.ReleasedIn, err)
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
