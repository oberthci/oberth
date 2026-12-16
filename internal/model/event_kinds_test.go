package model

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestEventKindsMatchContractGolden(t *testing.T) {
	kinds := []EventKind{EventRunHoldEnded, EventRunFinished, EventRunHeld, EventRunLockWait, EventPromotionFinished, EventReleasePublished, EventPublicationFailed, EventRunUpdated, EventIssueUpdated, EventIssueLeased, EventIssueReleased}
	raw, err := json.Marshal(kinds)
	if err != nil {
		t.Fatal(err)
	}
	golden, err := os.ReadFile("testdata/event-kinds.golden")
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != strings.TrimSpace(string(golden)) {
		t.Fatal("event contract changed", string(raw))
	}
	for _, k := range kinds {
		if !k.Valid() {
			t.Fatal("contract kind refused", k)
		}
	}
	for _, k := range []EventKind{"admin.recorded", "branch.deleted", "issue.ci_observed", "unknown"} {
		if k.Valid() {
			t.Fatal("unapproved event kind", k)
		}
	}
	if !EventIssueUpdated.Global() || EventRunUpdated.Global() {
		t.Fatal("global event scope changed")
	}
}

func TestStandingWatchKindsAreIndependent(t *testing.T) {
	first := StandingWatchKinds()
	if len(first) != 5 {
		t.Fatal(first)
	}
	for _, kind := range first {
		if !EventKind(kind).Valid() || EventKind(kind).Global() {
			t.Fatal(kind)
		}
	}
	first[0] = "changed"
	if StandingWatchKinds()[0] != string(EventRunHeld) {
		t.Fatal("caller changed shared kinds")
	}
}

func TestCIFactKindsAreIndependent(t *testing.T) {
	want := []string{"run.held", "run.hold_ended", "run.finished", "promotion.finished", "publication.failed", "release.published"}
	first := CIFactKinds()
	if !slices.Equal(first, want) {
		t.Fatal("CI fact kinds differ", first)
	}
	first[0] = "changed"
	if !slices.Equal(CIFactKinds(), want) {
		t.Fatal("caller changed shared CI facts")
	}
}
