package service_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"time"
)

type reviewRunReads struct {
	service.RunStore
	calls, rows int
	filters     []stateport.RunFilter
}

func (r *reviewRunReads) Runs(ctx context.Context, f stateport.RunFilter) ([]stateport.Run, error) {
	rows, err := r.RunStore.Runs(ctx, f)
	r.filters = append(r.filters, f)
	r.calls++
	r.rows += len(rows)
	return rows, err
}
func (r *reviewRunReads) ReadRunList(ctx context.Context, f stateport.RunListFilter, holdSince *time.Time, held func(stateport.Run) bool) (stateport.RunListPage, error) {
	page, err := r.RunStore.ReadRunList(ctx, f, holdSince, held)
	r.calls++
	r.rows += len(page.Runs)
	return page, err
}

func TestReviewHeldCountsHistoryCost(t *testing.T) {
	t.Parallel()
	// Queries stay serial: they reset and assert one shared read-count spy.
	p := people(t)
	seedListMeasurement(t, p)
	db, err := sql.Open("sqlite", p.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old := at().Add(-48 * time.Hour).Format(time.RFC3339Nano)
	_, err = db.ExecContext(t.Context(), `UPDATE runs SET status='passed',summary=json_set(summary,'$.status','passed','$.created_at',?,'$.finished_at',?),origin=json_set(origin,'$.assist_requested',json(CASE WHEN sequence%2=0 THEN 'true' ELSE 'false' END),'$.workflow_uid',id||'-native')`, old, old)
	if err != nil {
		t.Fatal(err)
	}
	reads := &reviewRunReads{RunStore: p.state}
	p.f.c.Runs = reads
	p.f.c.Catalog = p.state
	p.f.restart(t)
	for _, q := range []apicontract.UpstreamViewArgs{{ByRepo: true}, {ByRepo: true, Since: at().Add(-time.Hour).Format(time.RFC3339Nano)}, {ByRepo: true, Held: true}} {
		reads.calls, reads.rows = 0, 0
		call, err := p.f.s.Views().Counts.Handler.Prepare(t.Context(), adminCaller(), q)
		got, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		groups := 0
		if got.Repositories != nil {
			groups = len(*got.Repositories)
		}
		t.Logf("held=%v since=%q groups=%d history_pages=%d decoded_runs=%d", q.Held, q.Since, groups, reads.calls, reads.rows)
		if q.Held && (got.Held == nil || *got.Held != 0) {
			t.Fatal("wrong empty hold count", got)
		}
		if q.Held && reads.rows > stateport.RunPageLimit {
			t.Errorf("zero-hold count decoded %d unrelated old runs; expected bounded candidate read", reads.rows)
		}
	}
	assertHeldListHistoryCost(t, p, reads)

}
func assertHeldListHistoryCost(t *testing.T, p *peopleFixture, reads *reviewRunReads) {
	t.Helper()
	for _, q := range []apicontract.RunListArgs{{View: "held"}, {Held: true}} {
		reads.calls, reads.rows = 0, 0
		call, err := p.f.s.Service.PrepareRunList(t.Context(), adminCaller(), q)
		page, err := execute(t.Context(), call, err)
		if err != nil || len(page.Runs) != 0 || reads.calls != 1 || reads.rows != 0 {
			t.Fatalf("view=%q held=%v empty held list: pages=%d decoded=%d runs=%d err=%v", q.View, q.Held, reads.calls, reads.rows, len(page.Runs), err)
		}
		t.Logf("view=%q held=%v history_pages=%d decoded_runs=%d", q.View, q.Held, reads.calls, reads.rows)
	}

}
func TestReviewGroupedScopeAndLegacyBytes(t *testing.T) {
	f := setup(t)
	f.seed("running")
	for _, selected := range []*string{nil, new("*"), new("origin"), new("origin,private"), new(""), new("private")} {
		for _, repo := range []string{"", repository} {
			q := apicontract.UpstreamViewArgs{ByRepo: true, Upstreams: selected, Repo: repo}
			call, err := f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), q)
			got, err := execute(t.Context(), call, err)
			if err != nil {
				t.Fatal(err)
			}
			want := 1
			if selected != nil && (*selected == "" || *selected == "private") {
				want = 0
			}
			if got.Running != want || got.Repositories == nil || len(*got.Repositories) != want {
				t.Fatalf("selection=%v repo=%s got=%+v", selected, repo, got)
			}
		}
	}
}

func TestRunCountsRetainLegacyBytes(t *testing.T) {
	f := setup(t)
	f.seed("running")
	call, err := f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{})
	got, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(wire) != `{"queued":0,"running":1,"passed":0,"failed":0,"cancelled":0}` {
		t.Fatal(string(wire))
	}
	t.Log("legacy bytes:", string(wire))
}
