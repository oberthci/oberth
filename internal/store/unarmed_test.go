package store

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestUnarmedPlanMetadataSurvivesInvalidWorkflow(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "unarmed-plan")
	plan := admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "armed", HoldEligible: true, HoldArmed: true}, {Path: "secret", HoldRefusal: "reads a secret"}}}
	raw, err := json.Marshal(plan)
	requireOK(t, err)
	for _, requested := range []bool{false, true} {
		_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET origin=json_set(origin,'$.assist_requested',json(?)),admission=json_set(admission,'$.workflow',42,'$.plan',json(?)) WHERE id=?`, encode(requested), string(raw), r.ID)
		requireOK(t, err)
		got, err := s.LookupRun(t.Context(), nil, r.ID)
		requireOK(t, err)
		if got.Admission.Workflow != nil {
			t.Fatal("decoded complete workflow")
		}
		if requested && !reflect.DeepEqual(got.Admission.Plan, plan) {
			t.Fatal("lost frozen arming decisions", got.Admission.Plan)
		}
		if !requested && len(got.Admission.Plan.Entries) != 0 {
			t.Fatal("ordinary metadata decoded assist plan")
		}
	}
}
