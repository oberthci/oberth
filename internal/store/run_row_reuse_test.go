package store

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunRowsReuseWorkAfterUnrelatedCommit(t *testing.T) {
	s, _ := sizedListCostFixture(t, 1240)
	db, meter := meteredReaders(s, true)
	requireOK(t, s.readers.Close())
	s.readers = db
	f := stateport.RunFilter{Limit: 100}
	_, err := s.Runs(t.Context(), f)
	requireOK(t, err)
	if meter.decoded.Load() != 100 || meter.queries.Load() != 1 {
		t.Fatal("cold projection work", meter.decoded.Load(), meter.queries.Load())
	}
	commitListNoise(t, s)
	meter.queries.Store(0)
	meter.decoded.Store(0)
	_, err = s.Runs(t.Context(), f)
	requireOK(t, err)
	if meter.decoded.Load() != 0 || meter.queries.Load() != 1 {
		t.Fatalf("unchanged page decoded=%d queries=%d; want 0 decoded and 1 narrow query", meter.decoded.Load(), meter.queries.Load())
	}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.detail','only this row changed') WHERE id='list-cost-1240'`)
	requireOK(t, err)
	meter.queries.Store(0)
	meter.decoded.Store(0)
	_, err = s.Runs(t.Context(), f)
	requireOK(t, err)
	if meter.decoded.Load() != 1 || meter.queries.Load() != 2 {
		t.Fatalf("one changed row decoded=%d queries=%d; want 1 decoded and 2 queries", meter.decoded.Load(), meter.queries.Load())
	}
}

// Change exactly one durable input, including inputs which do not advance the
// control revision. Compare against the uncached history query, not this cache.
func TestRunRowsEachDependency(t *testing.T) {
	for _, tc := range []struct{ name, sql string }{
		{"revision", `revision=revision+1`},
		{"sequence", `sequence=sequence+10000`},
		{"summary status", `summary=json_set(summary,'$.status','failed')`},
		{"summary ref", `summary=json_set(summary,'$.ref','refs/heads/changed')`},
		{"failed step", `summary=json_set(summary,'$.failure.failed_step','test-00')`},
		{"default branch binding", `admission=json_set(admission,'$.source_bindings[0].export."$payload"','different-export')`},
		{"failure", `summary=json_set(summary,'$.failure.failure_class','author')`},
		{"admitted name", `admission=json_set(admission,'$.plan.entries[0].name','new build name')`},
		{"repository", `repo_id=(SELECT id FROM repositories WHERE canonical='origin/team/cost-02')`},
		{"summary", `summary=json_set(summary,'$.detail','new detail')`},
		{"origin", `origin=json_set(origin,'$.actor','different owner')`},
		{"admission", `admission=json_set(admission,'$.plan.entries[0].credential_reason','new qualification')`},
		{"status", `status='failed'`},
		{"release", `release=1`},
		{"counts", `steps_running=7`},
		{"presence", `admission=NULL`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := sizedListCostFixture(t, 1)
			_, err := s.writer.ExecContext(t.Context(), `INSERT INTO payloads(digest,value) VALUES('different-export','{"default_branch":{"ref":"refs/heads/different"}}')`)
			requireOK(t, err)
			f := stateport.RunFilter{Limit: 1}
			before, err := s.Runs(t.Context(), f)
			requireOK(t, err)
			if len(s.runRows.values) != 1 {
				t.Fatal("fixture did not retain the row")
			}
			_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET `+tc.sql+` WHERE id='list-cost-1'`)
			requireOK(t, err)
			got, err := s.Runs(t.Context(), f)
			requireOK(t, err)
			q, args := runListQuery(f, 0)
			want := differentialHistory(t, s, q, args)
			if !reflect.DeepEqual(got, want) || reflect.DeepEqual(got, before) {
				t.Fatalf("dependency %s stale or ineffective: got=%s want=%s before=%s", tc.name, encode(got), encode(want), encode(before))
			}
		})
	}
}

func TestRunRowsDanglingExportBecomesAvailable(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(fmt.Sprint("fallback=", fallback), func(t *testing.T) {
			s, _ := sizedListCostFixture(t, 1)
			bindings := `[{"descriptor":{"kind":"main"},"export":{"$payload":"late-export"}}]`
			if fallback {
				_, err := s.writer.ExecContext(t.Context(), `INSERT INTO payloads(digest,value) VALUES('fallback-export','{"default_branch":{"ref":"refs/heads/fallback"}}')`)
				requireOK(t, err)
				bindings = `[{"descriptor":{"kind":"main"},"export":{"$payload":"late-export"}},{"descriptor":{"kind":"main"},"export":{"$payload":"fallback-export"}}]`
			}
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,'$.source_bindings',json(?)) WHERE id='list-cost-1'`, bindings)
			requireOK(t, err)
			f := stateport.RunFilter{Limit: 1}
			got, err := s.Runs(t.Context(), f)
			requireOK(t, err)
			want := ""
			if fallback {
				want = "refs/heads/fallback"
			}
			if got[0].DefaultBranchRef != want {
				t.Fatal(got)
			}
			_, err = s.writer.ExecContext(t.Context(), `INSERT INTO payloads(digest,value) VALUES('late-export','{"default_branch":{"ref":"refs/heads/late"}}')`)
			requireOK(t, err)
			got, err = s.Runs(t.Context(), f)
			requireOK(t, err)
			if got[0].DefaultBranchRef != "refs/heads/late" {
				t.Fatal("dangling export cached", got)
			}
		})
	}
}

func TestRunRowsBoundsAndDetachedResults(t *testing.T) {
	s, _ := sizedListCostFixture(t, 1)
	rows, err := s.Runs(t.Context(), stateport.RunFilter{Limit: 1})
	requireOK(t, err)
	r := rows[0]
	cache := new(runRowCache)
	key := runRowKey{sequence: r.Sequence, revision: r.Revision}
	cache.retain(key, r, 100)
	r.Admission.Plan.Entries[0].Name = "changed by producer"
	got, _, ok := cache.load(key)
	if !ok || got.Admission.Plan.Entries[0].Name != "build" {
		t.Fatal("producer aliased cache")
	}
	got.Admission.Plan.Entries[0].Name = "changed by consumer"
	got, _, _ = cache.load(key)
	if got.Admission.Plan.Entries[0].Name != "build" {
		t.Fatal("consumer aliased cache")
	}
	for i := range runRowEntries + 10 {
		cache.retain(runRowKey{sequence: int64(i)}, r, 100)
	}
	if len(cache.values) != runRowEntries || cache.bytes > generationReadBytes {
		t.Fatal("entry bound", len(cache.values), cache.bytes)
	}
	if _, _, ok := cache.load(key); ok {
		t.Fatal("old entry was not evicted")
	}
	cache = new(runRowCache)
	for i := range 10 {
		cache.retain(runRowKey{sequence: int64(i)}, r, generationReadBytes/3)
	}
	if len(cache.values) != 2 || cache.bytes > generationReadBytes {
		t.Fatal("byte bound", len(cache.values), cache.bytes)
	}
	cache.retain(key, r, generationReadBytes)
	if len(cache.values) != 2 {
		t.Fatal("oversized row retained")
	}
}

func TestRunRowsEmptyAdmissionPresence(t *testing.T) {
	s, _ := sizedListCostFixture(t, 1)
	f := stateport.RunFilter{Limit: 1}
	for _, body := range []any{nil, "", []byte{}, nil} {
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=? WHERE id='list-cost-1'`, body)
		requireOK(t, err)
		rows, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		if rows[0].HasAdmission != (body != nil) {
			t.Fatalf("presence changed for %T", body)
		}
	}
}

func TestRunRowsConcurrentSnapshots(t *testing.T) {
	s, _ := sizedListCostFixture(t, 1)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.detail','0'),steps_running=0 WHERE id='list-cost-1'`)
	requireOK(t, err)
	start := make(chan struct{})
	failures := make(chan error, 5)
	for range 4 {
		go func() {
			<-start
			for range 80 {
				rows, e := s.Runs(t.Context(), stateport.RunFilter{Limit: 1})
				if e == nil && (len(rows) != 1 || rows[0].Detail != fmt.Sprint(rows[0].Running)) {
					e = fmt.Errorf("torn row: %+v", rows)
				}
				if e != nil {
					failures <- e
					return
				}
			}
			failures <- nil
		}()
	}
	go func() {
		<-start
		for i := range 80 {
			_, e := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.detail',?),steps_running=? WHERE id='list-cost-1'`, fmt.Sprint(i), i)
			if e != nil {
				failures <- e
				return
			}
		}
		failures <- nil
	}()
	close(start)
	for range 5 {
		requireOK(t, <-failures)
	}
}

func TestRunRowsDuplicateExportKeysStayFresh(t *testing.T) {
	for _, body := range []string{
		`{"source_bindings":[{"descriptor":{"kind":"main"},"export":{"$payload":"late-export"}}],"source_bindings":[{"descriptor":{"kind":"main"},"export":{"$payload":"fallback-export"}}]}`,
		`{"source_bindings":[{"descriptor":{"kind":"main"},"export":{"$payload":"late-export","$payload":"fallback-export"}}]}`,
	} {
		s, _ := sizedListCostFixture(t, 1)
		_, err := s.writer.ExecContext(t.Context(), `INSERT INTO payloads(digest,value) VALUES('fallback-export','{"default_branch":{"ref":"refs/heads/fallback"}}')`)
		requireOK(t, err)
		_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=? WHERE id='list-cost-1'`, body)
		requireOK(t, err)
		f := stateport.RunFilter{Limit: 1}
		before, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		if before[0].DefaultBranchRef != "" {
			t.Fatal("fixture did not use SQLite's first key", before)
		}
		_, err = s.writer.ExecContext(t.Context(), `INSERT INTO payloads(digest,value) VALUES('late-export','{"default_branch":{"ref":"refs/heads/late"}}')`)
		requireOK(t, err)
		after, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		if after[0].DefaultBranchRef != "refs/heads/late" {
			t.Fatal("duplicate keys bypassed export completeness", after)
		}
	}
}

func TestRunRowsExportPayloadsAreImmutable(t *testing.T) {
	for _, tc := range []struct{ name, query string }{
		{"update", `UPDATE payloads SET value='{}'`},
		{"delete", `DELETE FROM payloads`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := sizedListCostFixture(t, 1)
			if _, err := s.writer.ExecContext(t.Context(), tc.query); err == nil {
				t.Fatal("referenced payload mutation was allowed")
			}
		})
	}
}

func TestRepositoryRunRowsKeepOriginalWork(t *testing.T) {
	s, _ := sizedListCostFixture(t, 240)
	db, meter := meteredReaders(s, true)
	requireOK(t, s.readers.Close())
	s.readers = db
	f := stateport.RunFilter{LatestRepository: true, Limit: 100}
	for range 2 {
		commitListNoise(t, s)
		meter.queries.Store(0)
		meter.decoded.Store(0)
		rows, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		if len(s.runRows.values) != 0 || meter.queries.Load() != 1 || meter.decoded.Load() != int64(len(rows)) {
			t.Fatalf("repository projection changed: retained=%d queries=%d decoded=%d rows=%d", len(s.runRows.values), meter.queries.Load(), meter.decoded.Load(), len(rows))
		}
	}
}

func TestFirstRunListPayloadWork(t *testing.T) {
	// The codec puts the same export behind 41 bindings in each run. Even one
	// completeness check per run costs over 170,000 SQLite steps per page.
	s, repos := sizedListCostFixture(t, 240)
	path, options := s.path, s.options
	requireOK(t, s.Close())
	s, err := Open(t.Context(), path, options)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	f := stateport.RunFilter{Repositories: repos, Limit: 100}
	page, args := runListSelection(f, 0)
	query := runHistoryInputQuery(page)
	rows, _, steps := holdSQLWork(t, s, query, args)
	t.Logf("first page: rows=%d VM steps=%d", rows, steps)
	const budget = 145000
	if rows != f.Limit || steps > budget {
		t.Fatalf("first page: rows=%d VM steps=%d, want %d rows within %d steps", rows, steps, f.Limit, budget)
	}
	// Count successful completeness seeks separately from the native work
	// meter. The selected main export already proves that this digest exists.
	observed := strings.Replace(query, "payload_list_refs.digest=refs.digest", "payload_list_refs.digest=refs.digest AND oberth_test_holdsql_visit(payload_list_refs.digest)", 1)
	holdSQLVisits.Store(0)
	holdSQLWork(t, s, observed, args)
	if seeks := holdSQLVisits.Load(); seeks != 0 {
		t.Fatalf("completeness repeated the main export seek %d times", seeks)
	}
}

func TestFirstRunListProjectsWithoutSortingAdmissions(t *testing.T) {
	s, _ := sizedListCostFixture(t, 3)
	f := stateport.RunFilter{Limit: 2}
	page, args := runListSelection(f, 0)
	plan := boundQueryPlan(t, s, runHistoryInputQuery(page), args)
	if strings.Contains(plan, "USE TEMP B-TREE FOR ORDER BY") {
		t.Fatalf("first page sorts wide admission records:\n%s", plan)
	}
	got, err := s.Runs(t.Context(), f)
	requireOK(t, err)
	want := differentialHistory(t, s, runHistoryQuery(page, false), args)
	if !reflect.DeepEqual(got, want) || len(got) != 2 || got[0].Sequence <= got[1].Sequence {
		t.Fatal("cold and ordinary history differ", got, want)
	}
}

func TestColdRunRowsOrderByDescendingSequence(t *testing.T) {
	s, _ := sizedListCostFixture(t, 3)
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	page := `SELECT sequence AS page_sequence FROM runs ORDER BY sequence ASC LIMIT 2`
	rows, _, err := s.readRunPageRows(t.Context(), tx, runRowRead{query: page})
	requireOK(t, err)
	if len(rows) != 2 || rows[0].Sequence <= rows[1].Sequence {
		t.Fatal("cold first-page output must be newest first", rows)
	}
}
