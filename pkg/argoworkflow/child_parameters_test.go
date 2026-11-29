package argoworkflow

import (
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestScheduledChildRetainsSourceLocatorAndFrozenFacts(t *testing.T) {
	w := simpleWorkflow()
	r := requestFor(t, w)
	r.Mode, r.Trigger, r.RunID, r.ScheduledChild = admissioncontract.ModeSubmit, "schedule", "native-child", true
	g := newGraph(t.Context(), w, r, Policy{})
	g.inventory = &sourceInventory{usesSource: true}
	g.stampParameters(w, r)
	values := map[string]string{}
	for _, p := range w.Spec.Arguments.Parameters {
		values[p.Name] = p.Value.String()
	}
	for name, want := range map[string]string{"oberth-source": sourcecontract.ScheduledLocator, "oberth-ref": r.Ref, "oberth-sha": r.CommitSHA} {
		if values[name] != want {
			t.Fatal("scheduled child lost a frozen fact", name)
		}
	}
	for _, trigger := range []string{"branch", "tag"} {
		r.Trigger = model.RunTrigger(trigger)
		if requestModeValid(r) {
			t.Fatal("non-scheduled request claimed child authority")
		}
	}
}
