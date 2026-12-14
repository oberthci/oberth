package store

import (
	"database/sql/driver"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"modernc.org/sqlite"
)

//nolint:gochecknoglobals // Only the serial cost test uses this SQL function.
var listAdmissionVisits atomic.Int64

//nolint:gochecknoglobals // Only the serial cost test uses this SQL function.
var listAdmissionConversions atomic.Int64

//nolint:gochecknoinits // SQL functions must be registered before connections open.
func init() {
	sqlite.MustRegisterScalarFunction("oberth_test_list_admission", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		conversion := args[1] == int64(1)
		if conversion {
			listAdmissionConversions.Add(1)
		}
		switch v := args[0].(type) {
		case string:
			// A TEXT conversion reuses the immediately preceding validation parse.
			if !conversion {
				listAdmissionVisits.Add(1)
			}
		case []byte:
			// Stored admissions are UTF-8 object BLOBs; materialized JSONB objects
			// have a binary object header, never the ASCII opening brace.
			if len(v) > 0 && v[0] == '{' {
				listAdmissionVisits.Add(1)
			}
		}
		return args[0], nil
	})
}

func TestRunListAdmissionWorkBoundedByPageAfterCommit(t *testing.T) {
	s, repos := sizedListCostFixture(t, 240)
	modes := []string{"history", "latest ref", "latest repository"}
	// Each format covers all grouping modes; sizes and scopes rotate between
	// them. The diagnostic fixture retains its 3,000-row history separately.
	for _, tc := range []struct {
		storage string
		filters []stateport.RunFilter
	}{
		{"BLOB", []stateport.RunFilter{{Limit: 50, Repositories: repos}, {Limit: 100, Latest: true}, {Limit: 50, Repositories: repos, LatestRepository: true}}},
		{"TEXT", []stateport.RunFilter{{Limit: 100}, {Limit: 50, Repositories: repos, Latest: true}, {Limit: 100, LatestRepository: true}}},
	} {
		_, err := s.writer.ExecContext(t.Context(), "UPDATE runs SET admission=CAST(json_set(admission,'$.list_cost_id',id) AS "+tc.storage+")")
		requireOK(t, err)
		for i, f := range tc.filters {
			t.Run(fmt.Sprintf("%s/%s/limit=%d/scope=%d", tc.storage, modes[i], f.Limit, len(f.Repositories)), func(t *testing.T) {
				checkListAdmissionWork(t, s, f)
			})
		}
		if tc.storage == "BLOB" {
			t.Run("removal controls", func(t *testing.T) {
				checkListAdmissionControls(t, s, stateport.RunFilter{Limit: 50, Repositories: repos})
			})
		}
	}
}

func listAdmissionWork(t *testing.T, s *Store, q string, args []any) int64 {
	t.Helper()
	// Observe validation, conversion and all three projection consumers. BLOB
	// conversion reparses UTF-8 JSON; TEXT conversion reuses validation's cache.
	q = strings.ReplaceAll(q, "json_valid(runs.admission)", "json_valid(oberth_test_list_admission(runs.admission,0))")
	if strings.Contains(q, "jsonb(") {
		q = strings.Replace(q, "jsonb(", "jsonb(oberth_test_list_admission(", 1)
		q = strings.Replace(q, ") AS advice_body", ",1)) AS advice_body", 1)
	}
	for _, body := range []string{"runs.admission", "runs.advice_body", "coalesce(runs.advice_body,runs.admission)", "coalesce(runs.advice_body,CASE WHEN json_valid(runs.admission,10) THEN runs.admission END)"} {
		for _, function := range []string{"json_each", "json_type", "json_extract", "jsonb_each", "jsonb_extract"} {
			q = strings.ReplaceAll(q, function+"("+body+",", function+"(oberth_test_list_admission("+body+",0),")
		}
	}
	q = strings.ReplaceAll(q, "json_valid(raw.admission,10)", "json_valid(oberth_test_list_admission(raw.admission,0),10)")
	listAdmissionVisits.Store(0)
	listAdmissionConversions.Store(0)
	rows, err := s.readers.QueryContext(t.Context(), q, args...)
	requireOK(t, err)
	for rows.Next() {
		_, _, err := scanHistory(rows)
		requireOK(t, err)
	}
	requireOK(t, rows.Err())
	requireOK(t, rows.Close())
	return listAdmissionVisits.Load()
}

func commitListNoise(t *testing.T, s *Store) {
	t.Helper()
	conn, err := s.readers.Conn(t.Context())
	requireOK(t, err)
	defer conn.Close()
	var before, after int64
	requireOK(t, conn.QueryRowContext(t.Context(), "PRAGMA data_version").Scan(&before))
	_, err = s.writer.ExecContext(t.Context(), "UPDATE runs SET revision=revision+1 WHERE id='list-cost-seed'")
	requireOK(t, err)
	requireOK(t, conn.QueryRowContext(t.Context(), "PRAGMA data_version").Scan(&after))
	if before == after {
		t.Fatal("write did not commit a new data version")
	}
}

func listCostFixture(t *testing.T) (*Store, []string) {
	t.Helper()
	return sizedListCostFixture(t, 3000)
}

func sizedListCostFixture(t *testing.T, count int) (*Store, []string) {
	t.Helper()
	s := testStore(t)
	seed, _ := accepted(t, s, "list-cost-seed")
	var repos []string
	for i := range 19 {
		name := fmt.Sprintf("origin/team/cost-%02d", i)
		_, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, name)
		requireOK(t, err)
		repos = append(repos, name)
	}
	admission := realisticListAdmission(t, s)
	_, err := s.writer.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS(VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
 INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending)
 SELECT 'list-cost-'||i,repositories.id,CASE WHEN i%40=0 THEN 'refs/heads/main' ELSE 'refs/heads/topic-'||(i%40) END,'passed',0,runs.origin,
 json_set(runs.summary,'$.id','list-cost-'||i,'$.repo',repositories.canonical,'$.ref',CASE WHEN i%40=0 THEN 'refs/heads/main' ELSE 'refs/heads/topic-'||(i%40) END,'$.status','passed','$.failure',json('{"failed_step":"build"}')),
 ?,1,1,1 FROM n JOIN repositories ON repositories.canonical=printf('origin/team/cost-%02d',i%19)
 JOIN runs ON runs.id=?`, count, admission, seed.ID)
	requireOK(t, err)
	return s, repos
}

func checkListAdmissionWork(t *testing.T, s *Store, f stateport.RunFilter) {
	t.Helper()
	// A real committed write must invalidate the shared page. Verify it from
	// a held independent connection, not an UPDATE of an unchanged value.
	commitListNoise(t, s)
	rows, err := s.Runs(t.Context(), f)
	requireOK(t, err)
	q, args := runListQuery(f, 0)
	checkHistoryMaterializationBound(t, s, q, args)
	parsed := listAdmissionWork(t, s, q, args)
	if conversions := listAdmissionConversions.Load(); conversions != int64(len(rows)) {
		t.Fatalf("conversions observed=%d rows=%d", conversions, len(rows))
	}
	if parsed != int64(len(rows)) {
		t.Fatalf("admissions processed=%d returned=%d limit=%d", parsed, len(rows), f.Limit)
	}

	for _, r := range rows {
		if r.ID == "list-cost-seed" {
			continue
		}
		if r.DefaultBranchRef != "refs/heads/main" || r.DisplayReason != "credentials withheld" || len(r.Admission.Plan.Entries) != 1 || r.Admission.Plan.Entries[0].Name != "build" || r.Admission.Workflow != nil {
			t.Fatalf("page projection lost or expanded advice facts: %+v", r)
		}
	}
	t.Logf("rows=%d admissions=%d conversions=%d", len(rows), parsed, listAdmissionConversions.Load())
}

func checkListAdmissionControls(t *testing.T, s *Store, f stateport.RunFilter) {
	t.Helper()
	q, args := runListQuery(f, 0)
	old, oldArgs := originalRunListQuery(f, 0)
	control := listAdmissionWork(t, s, old, oldArgs)
	if control <= int64(f.Limit) {
		t.Fatalf("old-query removal control did not detect repeated admission work: %d rows=%d", control, f.Limit)
	}
	textQuery := strings.Replace(q, "jsonb(", "(", 1)
	textWork := listAdmissionWork(t, s, textQuery, args)
	if textWork <= int64(f.Limit) {
		t.Fatal("removing JSONB did not expose repeated text consumption", textWork)
	}
	t.Logf("rows=%d old=%d without JSONB=%d", f.Limit, control, textWork)
}

func realisticListAdmission(t *testing.T, s *Store) any {
	t.Helper()
	_, fixture, err := readMigrationFixture("testdata/migrations", 22)
	requireOK(t, err)
	fixture.Run.Admission.SourceBindings[0].Export.DefaultBranch = sourcecontract.Ref{Name: "refs/heads/main"}
	view := denseAdmission(t, fixture.Run.Admission, "list-cost-admission").View()
	view.Plan.Entries = []admissioncontract.PlanEntry{{Path: "build", Name: "build", CredentialReason: "credentials withheld"}}
	for i := range 110 {
		view.Plan.Entries = append(view.Plan.Entries, admissioncontract.PlanEntry{Path: fmt.Sprintf("test-%02d", i), Name: fmt.Sprintf("test %02d", i), SourceScope: "main", CredentialIntent: true, HoldEligible: true, HoldArmed: true})
	}
	sealed, err := admissioncontract.Seal(view)
	requireOK(t, err)
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	admission, err := storeAdmission(t.Context(), tx, sealed)
	requireOK(t, err)
	requireOK(t, tx.Commit())
	size := len(admission.([]byte))
	t.Logf("production codec admission=%d bytes, plan entries=%d, source bindings=%d", size, len(view.Plan.Entries), len(view.SourceBindings))
	if size < 29000 || size > 34000 {
		t.Fatalf("admission size=%d; want production-like 30 KB", size)
	}
	return admission
}

// Observe the actual materialized rows, before their history projection. One
// admission plus the small summary/origin fields fits; two whole bodies do not.
func checkHistoryMaterializationBound(t *testing.T, s *Store, query string, args []any) {
	t.Helper()
	var bodyBytes int
	requireOK(t, s.readers.QueryRowContext(t.Context(), "SELECT max(length(admission)) FROM runs").Scan(&bodyBytes))
	query = query[:strings.LastIndex(query, "\nSELECT ")] + "\nSELECT * FROM admitted"
	rows, err := s.readers.QueryContext(t.Context(), query, args...)
	requireOK(t, err)
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	requireOK(t, err)
	values, destinations := make([]any, len(columns)), make([]any, len(columns))
	for i := range values {
		destinations[i] = &values[i]
	}
	for rows.Next() {
		requireOK(t, rows.Scan(destinations...))
		bytes := 0
		for _, v := range values {
			switch v := v.(type) {
			case string:
				bytes += len(v)
			case []byte:
				bytes += len(v)
			default:
				bytes += 8
			}
		}
		if bytes > bodyBytes+2048 {
			t.Fatalf("materialized row retains redundant admission: bytes=%d budget=%d", bytes, bodyBytes+2048)
		}
	}
	requireOK(t, rows.Err())
	requireOK(t, rows.Close())
}
