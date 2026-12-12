package store

import (
	"database/sql/driver"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"modernc.org/libc"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

//nolint:gochecknoglobals // Only the serial cost test executes this test-only SQL function.
var holdSQLVisits atomic.Int64

//nolint:gochecknoinits // Register before any SQLite connections open, including parallel tests.
func init() {
	sqlite.MustRegisterScalarFunction("oberth_test_holdsql_visit", 1, func(_ *sqlite.FunctionContext, _ []driver.Value) (driver.Value, error) {
		holdSQLVisits.Add(1)
		return int64(1), nil
	})
}

func TestOpenHoldSQLExaminedRowsAtFiftyThousandRuns(t *testing.T) {
	s, r := fiftyThousandHoldRuns(t)
	f := stateport.RunFilter{HoldFinishedSince: &r.CreatedAt, Repositories: []string{r.Repo}, Limit: 7}
	latest, empty, latestRepo, current, counts, running := f, f, f, f, f, f
	latest.Latest = true
	latestRepo.LatestRepository = true
	current.CurrentRefs, current.Latest = true, true
	counts.Limit = stateport.RunPageLimit
	running.Active = true
	empty.Repositories = []string{}
	for _, tc := range []struct {
		name   string
		filter stateport.RunFilter
		before int64
		count  bool
	}{
		{"count", f, 0, true},
		{"list", f, 0, false},
		{"running", running, 0, false},
		{"count candidates", counts, 0, false},
		{"latest repository", latestRepo, 0, false},
		{"current refs", current, 0, false},
		{"latest", latest, 0, false},
		{"cursor", f, 12, false},
		{"empty scope", empty, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, args := runListQuery(tc.filter, tc.before)
			if tc.count {
				q, args = runCountGroupsQuery(tc.filter)
			}
			(holdSQLMeter{s: s, filter: tc.filter}).assertCost(t, q, args)
		})
	}
	// This equivalent membership query deliberately walks all runs. Check that
	// the meter sees the work even though SQL returns only twenty held IDs.
	q := `SELECT runs.id FROM runs NOT INDEXED WHERE runs.id IN (SELECT DISTINCT run_id FROM assist_cycles INDEXED BY assist_open_node WHERE outcome='open')`
	rows, examined, steps := holdSQLWork(t, s, q, nil)
	t.Logf("full-scan control: returned=%d sequential rows examined=%d VM steps=%d", rows, examined, steps)
	if rows != 20 || examined < 49999 || steps < 50000 {
		t.Fatal("SQL work meter missed discarded rows", rows, examined, steps)
	}
	// An empty eligibility window must also avoid history, for counts and lists.
	execute(t, s.writer, `UPDATE runs SET status='passed',summary=json_set(summary,'$.status','passed','$.finished_at','2020-01-01T00:00:00Z')`)
	for _, build := range []func(stateport.RunFilter) (string, []any){runCountGroupsQuery, func(f stateport.RunFilter) (string, []any) { return runListQuery(f, 0) }} {
		q, args := build(f)
		if rows := (holdSQLMeter{s: s, filter: f}).assertCost(t, q, args); rows != 0 {
			t.Fatal("empty candidate window returned history", rows)
		}
	}
}

func holdSQLWork(t *testing.T, s *Store, query string, args []any) (returned, examined, steps int) {
	t.Helper()
	conn, err := s.readers.Conn(t.Context())
	requireOK(t, err)
	defer conn.Close()
	requireOK(t, conn.Raw(func(raw any) error {
		// The pinned SQLite driver has no public statement-status interface.
		// Read its native statement handle while Raw owns the connection, and
		// keep the statement alive until both native counters have been read.
		native := raw.(*readerConn).sqliteReaderConn
		stmt, err := native.PrepareContext(t.Context(), query)
		requireOK(t, err)
		defer stmt.Close()
		handle := reflect.ValueOf(stmt).Elem().FieldByName("pstmt").Uint()
		if handle == 0 {
			t.Fatal("SQLite did not prepare a native statement", query)
		}
		bound := make([]driver.NamedValue, len(args))
		for i, arg := range args {
			value, err := driver.DefaultParameterConverter.ConvertValue(arg)
			requireOK(t, err)
			bound[i] = driver.NamedValue{Ordinal: i + 1, Value: value}
		}
		rows, err := stmt.(driver.StmtQueryContext).QueryContext(t.Context(), bound)
		requireOK(t, err)
		defer rows.Close()
		values := make([]driver.Value, len(rows.Columns()))
		for {
			err := rows.Next(values)
			if errors.Is(err, io.EOF) {
				break
			}
			requireOK(t, err)
			returned++
		}
		tls := libc.NewTLS()
		defer tls.Close()
		examined = int(sqlite3.Xsqlite3_stmt_status(tls, uintptr(handle), sqlite3.SQLITE_STMTSTATUS_FULLSCAN_STEP, 0))
		steps = int(sqlite3.Xsqlite3_stmt_status(tls, uintptr(handle), sqlite3.SQLITE_STMTSTATUS_VM_STEP, 0))
		return nil
	}))
	return returned, examined, steps
}

// Add a non-deterministic true predicate before each outer run predicate. SQLite
// still applies indexed constraints first; residual filtering follows the visit.
// VM counters above use the original SQL, so instrumentation cannot hide work.
func (m holdSQLMeter) examinedRows(t *testing.T, query string, args []any) int64 {
	t.Helper()
	for _, table := range []string{"runs", "candidate"} {
		if table == "candidate" && !strings.Contains(query, "FROM runs AS candidate") {
			continue
		}
		predicate, _ := runPredicateFor(m.filter, table)
		observed := "oberth_test_holdsql_visit(" + table + ".sequence) AND (" + predicate + ")"
		query = strings.NewReplacer("WHERE "+predicate, "WHERE "+observed, "AND "+predicate, "AND "+observed).Replace(query)
	}
	holdSQLVisits.Store(0)
	holdSQLWork(t, m.s, query, args)
	return holdSQLVisits.Load()
}

func (m holdSQLMeter) assertCost(t *testing.T, query string, args []any) int {
	t.Helper()
	rows, fullscan, steps := holdSQLWork(t, m.s, query, args)
	visited := m.examinedRows(t, query, args)
	t.Logf("returned=%d rows examined=%d fullscan steps=%d VM steps=%d", rows, visited, fullscan, steps)
	if visited > 100 || fullscan > 100 || steps > 10000 {
		t.Fatal("held SQL examined unrelated history", visited, fullscan, steps)
	}
	return rows
}

type holdSQLMeter struct {
	s      *Store
	filter stateport.RunFilter
}
