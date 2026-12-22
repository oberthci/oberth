package store

import (
	"database/sql"
	"reflect"
	"strings"
	"testing"
)

func TestRepositoryColdSelectionOutsideRetainedProjection(t *testing.T) {
	s, repos := groupListCostStore(t)
	filter := repositoryListCostFilter(repos)
	page, args := runListSelection(filter, 0)
	probe := probeQueries(t, s)
	got, err := s.Runs(t.Context(), filter)
	requireOK(t, err)
	selections, projections := 0, 0
	for _, q := range probe.takeQueries() {
		if q.text == page {
			selections++
		}
		if strings.Contains(q.text, "export_facts.complete") {
			projections++
			if strings.Contains(q.text, page) {
				t.Error("retained projection still compiles the branch selection")
			}
			if !strings.Contains(q.text, runRowSequencePage) {
				t.Error("retained projection did not use selected IDs")
			}
		}
	}
	if selections != 1 || projections != 1 {
		t.Fatalf("cold selection queries=%d projection queries=%d", selections, projections)
	}
	want := differentialHistory(t, s, runHistoryQuery(page, false), args)
	if !reflect.DeepEqual(got, want) {
		t.Fatal("separate cold selection changed the repository answer")
	}
}

func TestRepositoryColdSelectionKeepsSnapshot(t *testing.T) {
	s, repos := groupListCostStore(t)
	filter := repositoryListCostFilter(repos)
	page, args := runListSelection(filter, 0)
	before := differentialHistory(t, s, runHistoryQuery(page, false), args)
	if len(before) == 0 {
		t.Fatal("missing repository winners")
	}
	conn, err := s.readers.Conn(t.Context())
	requireOK(t, err)
	defer func() { requireOK(t, conn.Close()) }()
	var reader *readerConn
	requireOK(t, conn.Raw(func(raw any) error { reader = raw.(*readerConn); return nil }))
	original := reader.observe
	armed, reads := false, 0
	var mutationErr error
	reader.observe = func() {
		if original != nil {
			original()
		}
		if !armed {
			return
		}
		reads++
		if reads == 2 {
			_, mutationErr = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.detail','changed during projection'),steps_running=7 WHERE sequence=?`, before[0].Sequence)
		}
	}
	defer func() { reader.observe = original }()
	tx, err := conn.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	armed = true
	got, _, err := s.readRunPageRows(t.Context(), tx, runRowRead{query: page, args: args, repository: true})
	armed = false
	requireOK(t, err)
	requireOK(t, tx.Rollback())
	requireOK(t, mutationErr)
	if reads != 2 {
		t.Fatalf("cold read statements=%d; want selection then projection", reads)
	}
	if !reflect.DeepEqual(got, before) {
		t.Fatal("cold projection crossed its selection snapshot")
	}
	after := differentialHistory(t, s, runHistoryQuery(page, false), args)
	if reflect.DeepEqual(before, after) {
		t.Fatal("concurrent write did not change the reference answer")
	}
	next, err := s.Runs(t.Context(), filter)
	requireOK(t, err)
	if !reflect.DeepEqual(next, after) {
		t.Fatal("next repository read retained the old snapshot")
	}
}
