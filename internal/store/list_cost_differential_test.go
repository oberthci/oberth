package store

import (
	"database/sql"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestStatusListSelectorKeepsAggregateAnswers(t *testing.T) {
	s := testStore(t)
	seedUncachedRunList(t, s, 173)
	cutoff := time.Date(2026, 11, 16, 23, 0, 0, 0, time.UTC)
	for _, status := range []stepmodel.RunStatus{"passed", "failed", "running", "queued", "cancelled"} {
		for _, view := range []string{"all", "running", "held", "failed-today", "passed-today"} {
			filter := uncachedRunListFilters()[0].filter
			filter.Status, filter.View, filter.Limit = status, view, 7
			compareStatusListScopes(t, s, filter, cutoff)
		}
	}
}

func compareStatusListScopes(t *testing.T, s *Store, filter stateport.RunListFilter, cutoff time.Time) {
	t.Helper()
	for _, scope := range [][]string{nil, {}, {"origin/team/repo1"}} {
		for _, cursor := range []int64{0, 94} {
			for _, newer := range []bool{false, true} {
				filter.SelectedRepos, filter.Before, filter.Newer = scope, cursor, newer
				read := runListRead{filter: filter, holdSince: &cutoff, observe: uncachedListHeld, cursor: cursor}
				tx, err := s.auditReaders.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
				requireOK(t, err)
				want, err := s.aggregateRunList(t.Context(), tx, read)
				requireOK(t, err)
				requireOK(t, tx.Rollback())
				got, err := s.ReadRunList(t.Context(), filter, &cutoff, uncachedListHeld)
				requireOK(t, err)
				if encode(got) != encode(want) {
					t.Fatalf("status=%s view=%s scope=%v cursor=%d newer=%t\ngot %s\nwant %s", filter.Status, filter.View, scope, cursor, newer, encode(got), encode(want))
				}
			}
		}
	}
}
