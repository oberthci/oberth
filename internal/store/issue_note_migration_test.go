package store

import (
	"slices"
	"testing"
)

func TestNoteMigrationPreservesAuthoredLinks(t *testing.T) {
	const text = "Status\n\n[On call][ops@team]\nSee the roster.\n\n[ops@team]: /roster"
	const body = text + "\n\n[review.1@node]\nFirst\n\n[On call@node]\nSecond"
	const want = text + "\n\n[review.1]\nFirst\n\n[On call]\nSecond"
	got, lines := stripLegacyNoteHosts(body, map[string]bool{"On call": true})
	if got != want || !slices.Equal(lines, []int{8, 11}) {
		t.Fatalf("migrated lines %v, body %q, want %q", lines, got, want)
	}
}
