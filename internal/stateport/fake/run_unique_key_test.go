package fake

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A fixture that copies a run must not give two runs one list key.
func TestSeededRunsKeepTheirOwnListKeys(t *testing.T) {
	f := NewRuns(func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) })
	want := []string{}
	for i := range 8 {
		id := fmt.Sprintf("%032x", i+1)
		f.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: id, Repo: "origin/team/repo", Status: stepmodel.RunPassed}, Sequence: 1})
		want = append([]string{id}, want...)
	}
	got, cursor := []string{}, ""
	for range want {
		q := stateport.RunListFilter{RunFilter: stateport.RunFilter{Cursor: cursor, Limit: 1}}
		page, err := f.ReadRunList(t.Context(), q, nil, func(stateport.Run) bool { return false })
		if err != nil || len(page.Runs) != 1 {
			t.Fatalf("page after %q: %d runs, %v", cursor, len(page.Runs), err)
		}
		cursor = page.Runs[0].ID
		got = append(got, cursor)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pages %v, want %v", got, want)
	}
}
