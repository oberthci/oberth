package main

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (f *heldStatusFixture) sourceShareRead(t *testing.T, caller apicontract.Caller, selector string, q apicontract.RunLogsArgs) (apicontract.LogResult, error) {
	t.Helper()
	var call apicontract.Call[apicontract.LogResult]
	var err error
	if selector == "sha" {
		call, err = f.svc.PrepareRunLogs(t.Context(), caller, apicontract.RunLogsArgs{SHA: *f.run.CommitSHA, Repo: f.run.Repo, NodeID: q.NodeID, Container: q.Container, SourceOffset: q.SourceOffset, SourceUID: q.SourceUID, SourceClose: q.SourceClose})
	} else {
		call, err = f.svc.PrepareRunLogs(t.Context(), caller, q)
	}
	if err != nil {
		return apicontract.LogResult{}, err
	}
	return call(liveLogContext(t))
}

func TestSourceCursorIdentityShareAcrossLogSelectorsAndCredentials(t *testing.T) {
	f, _, caller := heldLogReader(t)
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: "node", Container: "main", SourceOffset: new(int64(0))}
	var first apicontract.LogResult
	for i := range 8 {
		caller.CredentialID = fmt.Sprintf("credential-%d", i)
		selector := []string{"id", "sha"}[i%2]
		page, err := f.sourceShareRead(t, caller, selector, q)
		if err != nil {
			t.Fatalf("identity share %d: %v", i, err)
		}
		if i == 0 {
			first = page
		}
	}
	caller.CredentialID = "another-credential"
	if _, err := f.sourceShareRead(t, caller, "sha", q); err == nil || publicerr.Classify(err).Code() != publicerr.Unavailable {
		t.Fatal("one identity exceeded its eight-cursor share across credentials and selectors", err)
	}
	// An existing cursor remains usable at the quota, and close returns its slot.
	q.SourceUID, q.SourceOffset = first.Meta.SourceUID, new(first.Meta.SourceOffset)
	if _, err := f.sourceShareRead(t, caller, "id", q); err != nil {
		t.Fatal("quota blocked cursor continuation", err)
	}
	q.SourceClose = true
	if _, err := f.sourceShareRead(t, caller, "sha", q); err != nil {
		t.Fatal("quota blocked close", err)
	}
	q.SourceUID, q.SourceClose, q.SourceOffset = "", false, new(int64(0))
	if _, err := f.sourceShareRead(t, caller, "sha", q); err != nil {
		t.Fatal("close did not free identity slot", err)
	}
	// Other identities can fill their own shares up to the unchanged total of 64.
	fillSourceCursorShares(t, f, caller, q)
	caller.Actor.Identity = "reader-8"
	if _, err := f.sourceShareRead(t, caller, "id", q); err == nil || publicerr.Classify(err).Code() != publicerr.Unavailable || len(f.owner.sources.entries) != 64 {
		t.Fatal("global cursor bound changed", len(f.owner.sources.entries), err)
	}
}

func fillSourceCursorShares(t *testing.T, f *heldStatusFixture, caller apicontract.Caller, q apicontract.RunLogsArgs) {
	t.Helper()
	for identity := 1; identity < 8; identity++ {
		caller.Actor.Identity = fmt.Sprintf("reader-%d", identity)
		for range 8 {
			if _, err := f.sourceShareRead(t, caller, "id", q); err != nil {
				t.Fatal("another identity lost its share", identity, err)
			}
		}
	}
}
