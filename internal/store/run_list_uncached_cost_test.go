package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunListUncachedRowsBoundedByPageAndLiveWindow(t *testing.T) {
	for _, count := range []int{861, 8000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s := testStore(t)
			seedUncachedRunList(t, s, count)
			meter := meterServerReaders(t, s)
			cutoff := time.Date(2026, 11, 16, 23, 0, 0, 0, time.UTC)
			held := stateport.RunListHoldObserver(&cutoff, uncachedListHeld)
			for _, tc := range uncachedRunListFilters() {
				t.Run(tc.name, func(t *testing.T) {
					for range 2 {
						// An actual commit invalidates both facts and page caches.
						_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET revision=revision+1 WHERE sequence=1`)
						requireOK(t, err)
						before := meter.returned.Load()
						_, err = s.ReadRunList(t.Context(), tc.filter, &cutoff, held)
						requireOK(t, err)
						// Two bounded page reads, eight aggregate rows, at most
						// eight live candidates, and data-version observations.
						if read := meter.returned.Load() - before; read > 2*int64(tc.filter.Limit)+20 {
							t.Fatalf("uncached list read %d rows for limit %d at history size %d", read, tc.filter.Limit, count)
						}
					}
				})
			}
			// Removal control: retain the same observer and answer, but remove
			// the bound that enables aggregates. The meter must see the scan.
			f := uncachedRunListFilters()[0].filter
			before := meter.returned.Load()
			_, err := s.ReadRunList(t.Context(), f, nil, held)
			requireOK(t, err)
			if read := meter.returned.Load() - before; read < int64(count) {
				t.Fatalf("removal control missed candidate scan: %d rows", read)
			}
		})
	}
}
