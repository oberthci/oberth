package store

import (
	"fmt"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

// Runs accepted at one instant keep their own list keys, so pages neither lose nor repeat one.
func TestRunListPagesEachSimultaneousRunOnce(t *testing.T) {
	s := testStore(t)
	want := []string{}
	for i := range 5 {
		run, _ := accepted(t, s, fmt.Sprintf("simultaneous-%d", i))
		want = append([]string{run.ID}, want...)
	}
	read := func(cursor string, newer bool) string {
		q := stateport.RunListFilter{RunFilter: stateport.RunFilter{Cursor: cursor, Newer: newer, Limit: 1}}
		page, err := s.ReadRunList(t.Context(), q, nil, func(stateport.Run) bool { return false })
		requireOK(t, err)
		if len(page.Runs) == 0 {
			return ""
		}
		return page.Runs[0].ID
	}
	older := []string{}
	for id := read("", false); id != ""; id = read(id, false) {
		older = append(older, id)
	}
	newer := []string{want[4]}
	for id := read(want[4], true); id != ""; id = read(id, true) {
		newer = append([]string{id}, newer...)
	}
	if !slices.Equal(older, want) || !slices.Equal(newer, want) {
		t.Fatalf("older pages %v, newer pages %v, want %v", older, newer, want)
	}
	var last, next int64
	requireOK(t, s.writer.QueryRowContext(t.Context(), `SELECT max(sequence) FROM runs`).Scan(&last))
	requireOK(t, s.writer.QueryRowContext(t.Context(), `SELECT seq+1 FROM sqlite_sequence WHERE name='runs'`).Scan(&next))
	if next != last+1 {
		t.Fatalf("next run would get number %d after %d; a removed number must stay used", next, last)
	}
}
