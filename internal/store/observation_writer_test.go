package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestObservationWriterTimeoutNamesRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := sizedObservationStore(t, 4)
		_, release, err := s.beginWrite(t.Context())
		requireOK(t, err)
		var releaseOnce sync.Once
		defer releaseOnce.Do(release)
		row := budgetObservation(s, "owner", 0)
		start := time.Now() //nolint:forbidigo // Measures virtual time in synctest.
		err = s.InsertObservation(t.Context(), row)
		elapsed := time.Since(start) //nolint:forbidigo // Measures virtual writer acquisition time.
		e := publicerr.Classify(err)
		if !errors.Is(err, context.DeadlineExceeded) || e.Code() != publicerr.Unavailable || e.Reason() != "database writer is locked" {
			t.Fatal("writer acquisition timeout lost its cause", err)
		}
		if elapsed != 5*time.Second || elapsed != s.options.BusyTimeout {
			t.Fatal("writer did not refuse at its default acquisition timeout", elapsed)
		}
		if e.Remedy() != "Wait for the active writer to finish, then retry within a new deadline." {
			t.Fatal("writer refusal lost its explicit retry", e.Remedy())
		}
		t.Logf("InsertObservation refused after %s: %s; %s", elapsed, e.Reason(), e.Remedy())
		releaseOnce.Do(release)
		var count int
		requireOK(t, s.readers.QueryRowContext(t.Context(), observationCountQuery).Scan(&count))
		if count != 0 {
			t.Fatal("refused observation was admitted", count)
		}
		// Only an explicit caller retry may create the refused observation.
		requireOK(t, s.InsertObservation(t.Context(), row))
		_, err = s.Observation(t.Context(), row.Owner, row.ID)
		requireOK(t, err)
	})
}
