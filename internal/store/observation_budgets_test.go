package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
	t.Parallel()
	for _, n := range []int{4, 30, 100} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			s := sizedObservationStore(t, n)
			for i := range n {
				owner := fmt.Sprintf("agent-%d", i)
				for j := range 64 {
					requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, owner, j)))
				}
			}
			for i := range 64 {
				requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "coordinator", i)))
			}
			requireObservationRefusal(t, s.InsertObservation(t.Context(), budgetObservation(s, "coordinator", 64)), "Identity observation limit reached.")
			// Durable Tasks own no connection, goroutine or descriptor globally.
			requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "extra", 0)))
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
	t.Parallel()
	s := sizedObservationStore(t, 3)
	for i := range 3 {
		owner := fmt.Sprintf("agent-%d", i)
		for j := range 1024 {
			v := settledObservation(s, owner, j, "cancelled")
			requireOK(t, s.InsertObservation(t.Context(), v))
		}
		v := budgetObservation(s, owner, 1024)
		v.Status = "cancelled"
		requireObservationRefusal(t, s.InsertObservation(t.Context(), v), "Observation retention limit reached.")
	}
	extra := budgetObservation(s, "extra", 0)
	requireOK(t, s.InsertObservation(t.Context(), extra))
	extra.ID = "after-expiry"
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
			} else {
				t.Error(err)
			}
		})
	}
	joined.Wait()
	if accepted.Load() != 224 {
		t.Fatal("live Tasks acquired a global cap", accepted.Load())
	}
}

func TestObservationRetentionEvictsLargestOwnersOldestFinished(t *testing.T) {
	s := sizedObservationStore(t, 1)
	for _, tc := range []struct {
		owner string
		count int
	}{{"small", 324}, {"hog", 700}} {
		for i := range tc.count {
			v := budgetObservation(s, tc.owner, i)
			v.Status = "completed"
			if tc.owner == "small" {
				v.Created = v.Created.Add(-4 * time.Hour)
				v.Updated = v.Created
			} else if i < 2 {
				// Both live and overdue, unsettled Tasks must survive eviction.
				v.Status = "working"
				v.Created = v.Created.Add(-3 * time.Hour)
				if i == 1 {
					v.Deadline = v.Created
				}
			} else if i == 99 {
				v.Status = "failed"
				v.Created = v.Created.Add(-2 * time.Hour)
				v.Updated = v.Created
			}
			requireOK(t, s.InsertObservation(t.Context(), v))
		}
	}
	// A failed INSERT must roll back its eviction, too.
	if err := s.InsertObservation(t.Context(), budgetObservation(s, "small", 1)); err == nil {
		t.Fatal("duplicate creation succeeded")
	}
	_, err := s.Observation(t.Context(), "hog", "hog-99")
	requireOK(t, err)
	requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "new", 0)))
	if _, err := s.Observation(t.Context(), "hog", "hog-99"); err == nil {
		t.Fatal("oldest finished Task of biggest holder survived")
	}
	for _, id := range []string{"hog-0", "hog-1", "hog-2"} {
		_, err := s.Observation(t.Context(), "hog", id)
		requireOK(t, err)
	}
	_, err = s.Observation(t.Context(), "small", "small-0")
	requireOK(t, err)
	_, err = s.Observation(t.Context(), "new", "new-0")
	requireOK(t, err)
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), observationCountQuery).Scan(&count))
	if count != 1024 {
		t.Fatal("eviction did not preserve the retained ceiling", count)
	}
	assertObservationAccounting(t, s)
}

// A result that settled less than an hour ago keeps its promised hour.
func TestObservationRetentionKeepsFreshResults(t *testing.T) {
	s := sizedObservationStore(t, 1)
	for i := range 1024 {
		v := budgetObservation(s, fmt.Sprint(i/64), i)
		v.Status = "completed"
		requireOK(t, s.InsertObservation(t.Context(), v))
	}
	requireObservationRefusal(t, s.InsertObservation(t.Context(), budgetObservation(s, "extra", 0)), "Observation retention limit reached.")
	_, err := s.writer.ExecContext(t.Context(), `UPDATE observations SET value=json_set(value,'$.Updated',?) WHERE id='0-0'`, s.options.Clock().UTC().Add(-2*time.Hour).Format(time.RFC3339Nano))
	requireOK(t, err)
	requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "extra", 0)))
	if _, err := s.Observation(t.Context(), "0", "0-0"); err == nil {
		t.Fatal("eviction skipped the only settled result")
	}
}

func settledObservation(s *Store, owner string, i int, status string) stateport.ObservationRecord {
	v := budgetObservation(s, owner, i)
	v.Status, v.Created = status, v.Created.Add(-2*time.Hour)
	v.Updated = v.Created
	return v
}

func TestObservationRetentionNeverEvictsUnsettledTasks(t *testing.T) {
	s := sizedObservationStore(t, 1)
	for i := range 1024 {
		v := budgetObservation(s, fmt.Sprint(i/64), i)
		v.Deadline = v.Created.Add(-time.Hour)
		requireOK(t, s.InsertObservation(t.Context(), v))
	}
	extra := budgetObservation(s, "extra", 0)
	requireObservationRefusal(t, s.InsertObservation(t.Context(), extra), "Observation retention limit reached.")
	v := budgetObservation(s, "0", 0)
	v.Status, v.Revision, v.Updated = "cancelled", 2, v.Created.Add(-2*time.Hour)
	saved, err := s.SaveObservation(t.Context(), v, 1)
	requireOK(t, err)
	if !saved {
		t.Fatal("could not settle retained Task")
	}
	requireOK(t, s.InsertObservation(t.Context(), extra))
}

func TestObservationCountUsesIndexWithoutRowIteration(t *testing.T) {
	s := sizedObservationStore(t, 100)
	rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN "+observationCountQuery)
	requireOK(t, err)
	defer func() { requireOK(t, rows.Close()) }()
	count := false
	for rows.Next() {
		var address, p1, p2, p3, p5 int
		var opcode string
		var p4, comment any
		requireOK(t, rows.Scan(&address, &opcode, &p1, &p2, &p3, &p4, &p5, &comment))
		if opcode == "Next" || opcode == "Prev" || opcode == "AggStep" {
			t.Fatal("global count visits every retained row", opcode)
		}
		count = count || opcode == "Count"
	}
	requireOK(t, rows.Err())
	if !count {
		t.Fatal("global count lost SQLite's indexed Count")
	}
}

func TestObservationIdentityAdmissionRace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := sizedObservationStore(t, 4)
		delay := 2 * s.options.BusyTimeout
		// Quota correctness has no throughput deadline; the test runner bounds it.
		s.options.BusyTimeout = time.Duration(1<<63 - 1)
		_, release, err := s.beginWrite(t.Context())
		requireOK(t, err)
		var releaseOnce sync.Once
		defer releaseOnce.Do(release)
		var accepted atomic.Int64
		var joined sync.WaitGroup
		for i := range 96 {
			joined.Go(func() {
				err := s.InsertObservation(t.Context(), budgetObservation(s, "hog", i))
				if err == nil {
					accepted.Add(1)
				} else {
					requireObservationRefusal(t, err, "Identity observation limit reached.")
				}
			})
		}
		// Every caller is waiting on the real writer slot before time advances.
		synctest.Wait()
		<-time.After(delay)
		synctest.Wait()
		releaseOnce.Do(release)
		joined.Wait()
		if accepted.Load() != 64 {
			t.Fatal("identity Task admission raced", accepted.Load())
		}
	})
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

func TestObservationRetentionConfiguredLimitAndReleaseTime(t *testing.T) {
	options := testOptions()
	options.RetainedObservationsPerIdentity = new(2)
	s, err := Open(t.Context(), baselineDatabase.Path(t), options)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	for i := range 2 {
		v := budgetObservation(s, "busy", i)
		v.Status = "cancelled"
		v.Expires = s.options.Clock().Add(time.Duration(7+i) * time.Minute)
		requireOK(t, s.InsertObservation(t.Context(), v))
	}
	err = s.InsertObservation(t.Context(), budgetObservation(s, "busy", 2))
	requireObservationRefusal(t, err, "Observation retention limit reached.")
	if got := publicerr.Classify(err).Remedy(); got != "2/2 used; next slot frees in ~7m." {
		t.Fatal("quota refusal lost usage or earliest expiry", got)
	}
	// Quota is shared across credentials of an owner, independent of Task status.
	v := budgetObservation(s, "other", 0)
	requireOK(t, s.InsertObservation(t.Context(), v))
}

func TestObservationGlobalRetentionReleaseTime(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(fmt.Sprint(terminal), func(t *testing.T) {
			options := testOptions()
			options.Capacity = &runtimeconfig.Capacity{ConcurrentRuns: 1}
			options.RetainedObservationsPerIdentity = new(1)
			s, err := Open(t.Context(), baselineDatabase.Path(t), options)
			requireOK(t, err)
			t.Cleanup(func() { requireOK(t, s.Close()) })
			v := budgetObservation(s, "busy", 0)
			minutes := 25 * 60
			if terminal {
				v.Status = "completed"
				v.Updated = v.Updated.Add(-53 * time.Minute)
				minutes = 7
			}
			requireOK(t, s.InsertObservation(t.Context(), v))
			err = s.InsertObservation(t.Context(), budgetObservation(s, "other", 0))
			requireObservationRefusal(t, err, "Observation retention limit reached.")
			if got := publicerr.Classify(err).Remedy(); got != fmt.Sprintf("1/1 used; next slot frees in ~%dm.", minutes) {
				t.Fatal("global refusal lost earliest release", got)
			}
		})
	}
}

func TestObservationLoweredLimitReclaimsExpiredBacklog(t *testing.T) {
	s := sizedObservationStore(t, 4)
	for i := range 2100 {
		requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, fmt.Sprint(i/64), i)))
	}
	_, err := s.writer.ExecContext(t.Context(), `UPDATE observations SET expires=?`, s.options.Clock().Add(-time.Second).UTC().Format(timestampFormat))
	requireOK(t, err)
	// Reopening with a lower limit must make progress even beyond the prune batch.
	path, options := s.path, s.options
	requireOK(t, s.Close())
	options.RetainedObservationsPerIdentity = new(1)
	options.Capacity = &runtimeconfig.Capacity{ConcurrentRuns: 1}
	reopened, err := Open(t.Context(), path, options)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, reopened.Close()) })
	requireOK(t, reopened.InsertObservation(t.Context(), budgetObservation(reopened, "new", 0)))
}

func TestReviewLoweredRetentionReportsUsableSlot(t *testing.T) {
	for _, tc := range []struct {
		limit, minutes int
		expiries       []int
	}{
		{1, 9, []int{9, 7, 8}},
		{2, 8, []int{9, 7, 8}},
		{3, 7, []int{9, 7, 8}},
		{2, 7, []int{9, 7, 7}},
	} {
		t.Run(fmt.Sprint(tc), func(t *testing.T) {
			options := testOptions()
			now := options.Clock()
			options.Clock = func() time.Time { return now }
			options.RetainedObservationsPerIdentity = new(3)
			path := baselineDatabase.Path(t)
			s, err := Open(t.Context(), path, options)
			requireOK(t, err)
			for i, minutes := range tc.expiries {
				v := budgetObservation(s, "busy", i)
				v.Status = "cancelled"
				v.Tool, v.Session = "events_wait", fmt.Sprint("session-", i)
				v.Expires = now.Add(time.Duration(minutes) * time.Minute)
				v.Created = v.Expires.Add(-25 * time.Hour)
				v.Updated = v.Created.Add(time.Minute)
				v.Deadline = v.Updated
				requireOK(t, s.InsertObservation(t.Context(), v))
			}
			requireOK(t, s.Close())
			options.RetainedObservationsPerIdentity = &tc.limit
			s, err = Open(t.Context(), path, options)
			requireOK(t, err)
			t.Cleanup(func() { requireOK(t, s.Close()) })
			err = s.InsertObservation(t.Context(), budgetObservation(s, "busy", 3))
			requireObservationRefusal(t, err, "Observation retention limit reached.")
			got := publicerr.Classify(err).Remedy()
			if want := fmt.Sprintf("3/%d used; next slot frees in ~%dm.", tc.limit, tc.minutes); got != want {
				t.Fatal("refusal advertises expiry before a usable slot opens:", got, "want", want)
			}
			now = now.Add(time.Duration(tc.minutes-1) * time.Minute)
			err = s.InsertObservation(t.Context(), budgetObservation(s, "busy", 3))
			requireObservationRefusal(t, err, "Observation retention limit reached.")
			if got := publicerr.Classify(err).Remedy(); !strings.HasSuffix(got, "next slot frees in ~1m.") {
				t.Fatal("refusal lost remaining release time", got)
			}
			now = now.Add(time.Minute)
			requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "busy", 3)))
		})
	}
}

func TestObservationSessionRetentionSharedByIdentity(t *testing.T) {
	options := testOptions()
	now := options.Clock()
	options.Clock = func() time.Time { return now }
	options.RetainedObservationsPerIdentity = new(2)
	options.Capacity = &runtimeconfig.Capacity{ConcurrentRuns: 2}
	path := baselineDatabase.Path(t)
	s, err := Open(t.Context(), path, options)
	requireOK(t, err)
	for i, session := range []string{"watch-a", "watch-b"} {
		row := budgetObservation(s, "owner", i)
		row.Status = "completed"
		row.Tool, row.Session = "events_wait", session
		row.Expires = now.Add(time.Duration(7+i) * time.Minute)
		requireOK(t, s.InsertObservation(t.Context(), row))
	}
	requireOK(t, s.Close())
	s, err = Open(t.Context(), path, options)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	for _, session := range []string{"watch-a", "watch-b", "fresh-session", ""} {
		next := budgetObservation(s, "owner", 2)
		next.Tool, next.Session = "events_wait", session
		err = s.InsertObservation(t.Context(), next)
		requireObservationRefusal(t, err, "Observation retention limit reached.")
		if got := publicerr.Classify(err).Remedy(); got != "2/2 used; next slot frees in ~7m." {
			t.Fatal("identity refusal lost its ceiling or earliest expiry", got)
		}
	}
	for _, tool := range []string{"run_wait", "commit_wait"} {
		next := budgetObservation(s, "owner", 2)
		next.Tool = tool
		requireObservationRefusal(t, s.InsertObservation(t.Context(), next), "Observation retention limit reached.")
	}
	// The refused identity cannot consume the other identity's retained share.
	for i := range 2 {
		next := budgetObservation(s, "other", i)
		next.Tool, next.Session, next.Status = "events_wait", fmt.Sprint(i), "completed"
		requireOK(t, s.InsertObservation(t.Context(), next))
	}
	requireObservationRefusal(t, s.InsertObservation(t.Context(), budgetObservation(s, "third", 0)), "Observation retention limit reached.")
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), observationCountQuery).Scan(&count))
	if count != 4 {
		t.Fatal("global retained bound changed", count)
	}
	now = now.Add(7 * time.Minute)
	next := budgetObservation(s, "owner", 2)
	next.Tool, next.Session = "events_wait", "fresh-session"
	requireOK(t, s.InsertObservation(t.Context(), next))
}

func TestObservationSessionActiveBudgetShared(t *testing.T) {
	s := sizedObservationStore(t, 4)
	for i := range 64 {
		row := budgetObservation(s, "owner", i)
		row.Tool, row.Session = "events_wait", fmt.Sprint("session-", i%8)
		requireOK(t, s.InsertObservation(t.Context(), row))
	}
	next := budgetObservation(s, "owner", 64)
	next.Tool, next.Session = "events_wait", "fresh-session"
	requireObservationRefusal(t, s.InsertObservation(t.Context(), next), "Identity observation limit reached.")
}

func TestObservationSessionRetentionAdmissionRace(t *testing.T) {
	options := testOptions()
	options.RetainedObservationsPerIdentity = new(8)
	options.Capacity = &runtimeconfig.Capacity{ConcurrentRuns: 2}
	s, err := Open(t.Context(), baselineDatabase.Path(t), options)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	var accepted atomic.Int64
	var joined sync.WaitGroup
	for i := range 24 {
		joined.Go(func() {
			row := budgetObservation(s, "owner", i)
			row.Tool, row.Session, row.Status = "events_wait", fmt.Sprint(i), "cancelled"
			if err := s.InsertObservation(t.Context(), row); err == nil {
				accepted.Add(1)
			} else {
				requireObservationRefusal(t, err, "Observation retention limit reached.")
			}
		})
	}
	joined.Wait()
	if got := accepted.Load(); got != 8 {
		t.Fatal("sessions exceeded the identity's retained ceiling", got)
	}
	requireOK(t, s.InsertObservation(t.Context(), budgetObservation(s, "other", 0)))
}
