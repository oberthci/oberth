//go:build linux

package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func requireArmedAssistOffer(t *testing.T, run stateport.Run) {
	t.Helper()
	if !run.Origin.AssistRequested || run.Origin.HasAssistance() {
		t.Fatal("assist request was lost or prematurely counted", run.Origin)
	}
	if len(run.Admission.Plan.Entries) != 1 || !run.Admission.Plan.Entries[0].HoldArmed {
		t.Fatal("eligible assist request did not arm its hold", run.Admission.Plan)
	}
}

func requireOrdinaryAssistFallback(t *testing.T, run stateport.Run) {
	t.Helper()
	if run.Origin.AssistRequested || run.Origin.HasAssistance() {
		t.Fatal("default offer did not fall back to ordinary execution", run.Origin)
	}
	for _, entry := range run.Admission.Plan.Entries {
		if entry.HoldArmed {
			t.Fatal("ordinary fallback armed a hold", entry)
		}
	}
}
