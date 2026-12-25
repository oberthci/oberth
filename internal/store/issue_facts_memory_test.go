package store

import (
	"database/sql"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueFactsMemory5000(t *testing.T) {
	s := testStore(t)
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	for id := int64(1); id <= 5000; id++ {
		v := workspacePerformanceIssue(id, s.options.Clock())
		_, err = tx.ExecContext(t.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,?,?,?,?)`, id, v.Upstream, v.Repo, v.State, encode(v))
		requireOK(t, err)
	}
	seedFixtureMemberships(t, tx)
	requireOK(t, tx.Commit())
	tx, err = s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { requireOK(t, tx.Rollback()) }()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	facts, err := s.snapshotFacts(t.Context(), tx)
	if err != nil || len(facts) != 5000 {
		t.Fatal("facts", len(facts), err)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	retained := uint64(cap(facts)) * uint64(unsafe.Sizeof(issueFact{}))
	for _, fact := range facts {
		v := reflect.ValueOf(fact)
		for i := range v.NumField() {
			if v.Field(i).Kind() == reflect.String {
				retained += uint64(v.Field(i).Len())
			}
		}
		retained += uint64(cap(fact.labels)) * uint64(unsafe.Sizeof(""))
		for _, label := range fact.labels {
			retained += uint64(len(label))
		}
	}
	t.Logf("5000 issues, 4096-byte bodies: fact storage=%d bytes; retained heap delta=%d bytes", retained, int64(after.HeapAlloc)-int64(before.HeapAlloc))
	runtime.KeepAlive(s)
	if retained > 10_000_000 {
		t.Fatalf("issue facts exceed 10 MB: %d bytes", retained)
	}
}

func TestIssueSearchReadsFullBodyFromSnapshot(t *testing.T) {
	s := testStore(t)
	record := spec{"origin", "origin/team/repo", "", false, 0}.record(1)
	record.Body = strings.Repeat("b", 4096) + " TailNeedle"
	importIssue(t, s, record)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	f := model.IssueFilter{Query: "tailneedle", Limit: 50, Workspace: true}
	page, err := s.ScopedIssues(t.Context(), scope, f)
	requireOK(t, err)
	if page.Total != 1 || len(page.Issues) != 1 {
		t.Fatal("full body search", page)
	}
	body := strings.Repeat("c", 4096) + " UpdatedNeedle"
	_, err = s.UpdateIssue(t.Context(), importAdmin(), model.IssuePatch{ID: 1, Body: &body})
	requireOK(t, err)
	page, err = s.ScopedIssues(t.Context(), scope, f)
	requireOK(t, err)
	if page.Total != 0 || len(page.Issues) != 0 {
		t.Fatal("stale body search", page)
	}
	f.Query = "updatedneedle"
	page, err = s.ScopedIssues(t.Context(), scope, f)
	requireOK(t, err)
	if page.Total != 1 || len(page.Issues) != 1 {
		t.Fatal("updated full body search", page)
	}
}
