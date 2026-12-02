package store

import (
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/stateport"
)

func sizedObservationStore(t *testing.T, n int) *Store {
	t.Helper()
	options := testOptions()
	options.Capacity = &runtimeconfig.Capacity{ConcurrentRuns: n}
	s, err := Open(t.Context(), baselineDatabase.Path(t), options)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	return s
}

func budgetObservation(s *Store, owner string, i int) stateport.ObservationRecord {
	now := s.options.Clock().UTC()
	return stateport.ObservationRecord{ID: fmt.Sprintf("%s-%d", owner, i), Owner: owner, Tool: "run_wait", Status: "working", Revision: 1, Created: now, Updated: now, Deadline: now.Add(time.Hour), Expires: now.Add(25 * time.Hour), State: json.RawMessage(`{}`)}
}

func TestObservationFleetBudgets(t *testing.T) {
	for _, n := range []int{4, 30, 100} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			s := sizedObservationStore(t, n)
			for i := range n {
				owner := fmt.Sprintf("agent-%d", i)
				for j := range 4 {
					requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, owner, j)))
				}
			}
			for i := range 64 {
				requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "coordinator", i)))
			}
			requireObservationRefusal(t, s.InsertObservation(t.Context(), budgetObservation(s, "coordinator", 64)), "Identity observation limit reached.")
			extra := budgetObservation(s, "extra", 0)
			requireObservationRefusal(t, s.InsertObservation(t.Context(), extra), "Server observation limit reached.")
			old := budgetObservation(s, "coordinator", 0)
			old.Status, old.Revision = "cancelled", 2
			saved, err := s.SaveObservation(t.Context(), old, 1)
			requireOK(t, err)
			if !saved {
				t.Fatal("cancellation did not free active budget")
			}
			requireOK(t, s.InsertObservation(t.Context(), extra))
			requireObservationRefusal(t, s.InsertObservation(t.Context(), budgetObservation(s, "another", 0)), "Server observation limit reached.")
		})
	}
}

func TestObservationGlobalOrphansDoNotPinOtherAgents(t *testing.T) {
	s := sizedObservationStore(t, 1)
	for i := range 68 {
		old := budgetObservation(s, fmt.Sprintf("departed-%d", i/64), i)
		old.Deadline = s.options.Clock().Add(-time.Second)
		requireOK(t, s.InsertObservation(t.Context(), old))
	}
	requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "replacement", 0)))
}

func TestObservationRetainedBudgets(t *testing.T) {
	s := sizedObservationStore(t, 3)
	for i := range 3 {
		owner := fmt.Sprintf("agent-%d", i)
		for j := range 1024 {
			v := budgetObservation(s, owner, j)
			v.Status = "cancelled"
			requireOK(t, s.InsertObservation(t.Context(), v))
		}
		v := budgetObservation(s, owner, 1024)
		v.Status = "cancelled"
		requireObservationRefusal(t, s.InsertObservation(t.Context(), v), "Observation retention limit reached.")
	}
	extra := budgetObservation(s, "extra", 0)
	requireObservationRefusal(t, s.InsertObservation(t.Context(), extra), "Observation retention limit reached.")
	// Expired results do not consume the retained budget.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE observations SET expires=?`, s.options.Clock().Add(-time.Second).UTC().Format(timestampFormat))
	requireOK(t, err)
	requireOK(t, s.InsertObservation(t.Context(), extra))
}

func TestObservationFleetAdmissionRace(t *testing.T) {
	s := sizedObservationStore(t, 30)
	var accepted atomic.Int64
	var joined sync.WaitGroup
	for i := range 224 {
		joined.Go(func() {
			err := s.InsertObservation(t.Context(), budgetObservation(s, fmt.Sprint(i), 0))
			if err == nil {
				accepted.Add(1)
			} else if publicerr.Classify(err).Reason() != "Server observation limit reached." {
				t.Error(err)
			}
		})
	}
	joined.Wait()
	if accepted.Load() != 184 {
		t.Fatal("global Task admission raced", accepted.Load())
	}
}

func requireObservationRefusal(t *testing.T, err error, reason string) {
	t.Helper()
	if err == nil {
		t.Fatal("observation exceeded its budget")
	}
	e := publicerr.Classify(err)
	if e.Code() != publicerr.Unavailable || e.Reason() != reason {
		t.Fatal("wrong budget refusal", err)
	}
	requireOK(t, publicerr.CheckMessage(e.Reason(), 40))
	requireOK(t, publicerr.CheckMessage(e.Remedy(), 120))
}
