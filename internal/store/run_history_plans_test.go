package store

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestSharedHistoryPlansKeepRowFacts(t *testing.T) {
	s, _ := sizedListCostFixture(t, 6)
	const body = `{"plan":{"entries":[{"plan_path":"","name":"root"},{"plan_path":"build","name":"compile","credential_reason":"qualified","hold_refusal":"author: commit needed"},{"plan_path":"ship","name":"publish"},{"plan_path":"build","name":"second compile"}]},"source_bindings":[]}`
	for i := range 6 {
		status, step := "passed", "build"
		if i%2 == 1 {
			step = "ship"
		}
		if i == 3 {
			status = "failed"
		}
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(?,'$.plan.entries[0].name',?),status=?,summary=json_set(summary,'$.status',?,'$.failure.failed_step',?) WHERE id=?`, body, fmt.Sprint("root ", i/3), status, status, step, fmt.Sprint("list-cost-", i+1))
		requireOK(t, err)
	}
	f := stateport.RunFilter{Limit: 100}
	for round := range 2 {
		page, args := runListSelection(f, 0)
		want := differentialHistory(t, s, runHistoryQuery(page, false), args)
		got, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("shared plan changed row facts in round %d", round)
		}
		cutoff := s.options.Clock()
		listed, err := s.ReadRunList(t.Context(), stateport.RunListFilter{RunFilter: f}, &cutoff, func(stateport.Run) bool { return false })
		requireOK(t, err)
		for i := range want {
			want[i].Steps, want[i].NextStepOffset = nil, nil
		}
		if !reflect.DeepEqual(listed.Runs, want) {
			t.Fatalf("shared list plan changed row facts in round %d", round)
		}
		_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,'$.plan.entries[1].credential_reason','new qualification','$.plan.entries[1].name','new compile') WHERE id='list-cost-1'`)
		requireOK(t, err)
	}
}

func TestRepositoryPlanProjectionMatchesSharedFacts(t *testing.T) {
	s, repos := groupListCostStore(t)
	page, args := runListSelection(repositoryListCostFilter(repos), 0)
	for _, body := range []string{
		`{"plan":{"entries":[{"plan_path":"","name":"root"},{"plan_path":"build","name":"first","hold_refusal":"commit required","credential_reason":"qualified"},{"plan_path":"build","name":"second"}]}}`,
		`{"plan":{"entries":[{"plan_path":null,"name":"missing"},{"plan_path":0,"name":"zero"},{"plan_path":"","name":"root","credential_reason":""}]}}`,
		`{"plan":{"entries":[{"plan_path":"build","credential_\u0072eason":"escaped"}]}}`,
		`{"plan":{"entries":[{"credential_reason":null},{"credential_reason":false},{"credential_reason":"later"}]}}`,
		`{"plan":{"entries":[{"credential_reason":"first","credential_reason":"second"}]}}`,
		`{"plan":{"entries":[]}}`, `{"plan":{"entries":{}}}`,
		`{"plan":{"entries":{"first":{"plan_path":"build","name":"object entry"}}}}`,
		`{"plan":{"entries":false}}`,
		`{"plan":{"entries":null}}`, `{}`, ``,
	} {
		for _, conversion := range []string{"?", "CAST(? AS BLOB)", "jsonb(?)"} {
			if body == "" && conversion == "jsonb(?)" {
				continue
			}
			_, err := s.writer.ExecContext(t.Context(), "UPDATE runs SET admission="+conversion+",summary=json_set(summary,'$.display_reason','saved')", body)
			requireOK(t, err)
			want := runListSQLBytes(t, s, runHistoryQuery(page, false), args)
			got := runListSQLBytes(t, s, runRepositoryHistoryQuery(page, false), args)
			if encode(got) != encode(want) {
				t.Fatalf("projection differs for %s / %s", conversion, body)
			}
		}
	}
}
