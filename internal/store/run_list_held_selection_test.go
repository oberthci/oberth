package store

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestHeldPageReusesObservedSelection(t *testing.T) {
	s, repos := groupListCostStore(t)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='running',summary=json_set(summary,'$.status','running','$.finished_at',NULL),origin=json_set(origin,'$.assist_requested',json('true'),'$.workflow_name',id,'$.workflow_uid',id) WHERE sequence<=9;
 UPDATE runs SET patch_actors='["operator"]' WHERE sequence=7;
 UPDATE runs SET origin=json_set(origin,'$.resumed_from','earlier-run') WHERE sequence=8;`)
	requireOK(t, err)
	p := probeQueries(t, s)
	probeAuditQueries(t, s, p)
	held := func(r stateport.Run) bool { return r.HoldCandidate() && r.Sequence%3 != 0 }
	for _, f := range []stateport.RunListFilter{
		{}, {SelectedRepos: repos[:3]}, {SelectedRepos: []string{}},
		{RunFilter: stateport.RunFilter{Before: 5}},
		{RunFilter: stateport.RunFilter{Before: 5, Newer: true}},
		{RunFilter: stateport.RunFilter{Since: time.Date(2026, 11, 10, 0, 3, 0, 0, time.UTC)}},
		{RunFilter: stateport.RunFilter{Status: "running"}},
	} {
		f.View = "held"
		f.Repositories = repos
		f.Limit = 3
		want, err := s.ReadRunList(t.Context(), f, nil, held)
		requireOK(t, err)
		p.takeQueries()
		cutoff := s.options.Clock()
		got, err := s.ReadRunList(t.Context(), f, &cutoff, held)
		requireOK(t, err)
		if encode(got) != encode(want) {
			t.Fatalf("held selection changed for %+v\ngot=%s\nwant=%s", f, encode(got), encode(want))
		}
		for _, q := range p.takeQueries() {
			if strings.Contains(q.text, "SELECT runs.sequence,json_array_length(runs.patch_actors)>0") {
				t.Error("held page repeated selection after observing candidates")
			}
		}
	}
}
