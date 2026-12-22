package store

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestStepsReuseCompleteAssistedPlan(t *testing.T) {
	s, _ := sizedListCostFixture(t, 1)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET origin=json_set(origin,'$.assist_requested',json('true')) WHERE id='list-cost-1'`)
	requireOK(t, err)
	want, err := originalUnobservedSteps(t, s, "list-cost-1")
	requireOK(t, err)
	probe := probeQueries(t, s)
	got, err := s.Steps(t.Context(), "list-cost-1")
	requireOK(t, err)
	if encode(got) != encode(want) {
		t.Fatal("complete plan reuse changed steps")
	}
	for _, q := range probe.takeQueries() {
		if q.text == `SELECT json_extract(admission,'$.plan') FROM runs WHERE id=?` {
			t.Error("complete assisted plan was read twice")
		}
	}
}

func TestStepsPlanReuseMatchesOriginalFallback(t *testing.T) {
	s, _ := sizedListCostFixture(t, 1)
	var binary []byte
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT jsonb('{"plan":{"entries":[{"plan_path":"build","name":"binary"}]}}')`).Scan(&binary))
	bodies := []any{nil, "", `{}`, `{"plan":{}}`, `{"plan":{"entries":[]}}`,
		`{"plan":{"entries":[{"plan_path":"build","name":"one","credential_reason":"withheld"},{"plan_path":"test","name":"two","dynamic":true}]}}`,
		`{"plan":{"entries":[{"plan_path":"build","name":"first"}],"entries":[{"plan_path":"test","name":"last"}]}}`,
		`{"plan":{"$payload":"opaque-plan"}}`, `{plan:{entries:[{plan_path:'build',name:'historical'}]}}`, binary}
	for _, assist := range []bool{false, true} {
		for i, body := range bodies {
			t.Run(fmt.Sprintf("%t/%d", assist, i), func(t *testing.T) {
				_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=?,origin=json_set(origin,'$.assist_requested',json(?)) WHERE id='list-cost-1'`, body, fmt.Sprint(assist))
				requireOK(t, err)
				want, wantErr := originalUnobservedSteps(t, s, "list-cost-1")
				got, gotErr := s.Steps(t.Context(), "list-cost-1")
				if fmt.Sprint(wantErr) != fmt.Sprint(gotErr) || encode(got) != encode(want) {
					t.Fatalf("steps changed: got=%s/%v want=%s/%v", encode(got), gotErr, encode(want), wantErr)
				}
			})
		}
	}
}

func TestStepsPlanReuseUsesSQLiteOriginKeys(t *testing.T) {
	s, _ := sizedListCostFixture(t, 1)
	for _, origin := range []string{`{"assist_requested":false,"assist_requested":true}`, `{"assist_requested":true,"assist_requested":false}`} {
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET origin=?,summary=json_set(summary,'$.failure.failed_step',json_extract(admission,'$.plan.entries[0].plan_path')) WHERE id='list-cost-1'`, origin)
		requireOK(t, err)
		want, err := originalUnobservedSteps(t, s, "list-cost-1")
		requireOK(t, err)
		got, err := s.Steps(t.Context(), "list-cost-1")
		requireOK(t, err)
		if encode(got) != encode(want) {
			t.Fatal("Go origin keys substituted for SQLite's projection decision")
		}
	}
}

// Freeze the unobserved branch's original plan read, including its errors.
func originalUnobservedSteps(t *testing.T, s *Store, id string) ([]stepmodel.RunStep, error) {
	t.Helper()
	tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	r, err := readRun(t.Context(), tx, id, false)
	if err != nil {
		return nil, err
	}
	if r.HasAdmission {
		r.Admission.Plan, err = readPlan(t.Context(), tx, id)
		if err != nil {
			return nil, err
		}
	}
	nodes, err := readNodes(t.Context(), tx, id)
	if err != nil {
		return nil, err
	}
	return stateport.ProjectSteps(r, nodes), nil
}
