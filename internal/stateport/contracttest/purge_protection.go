package contracttest

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func checkPurgeProtection(t *testing.T, f RunFixture) {
	r := passedMovingRun(t, f, false)
	p := moving(t, f)
	a := stateport.Action{Actor: r.Origin.Actor}
	mustRun(t, p.BeginPurge(t.Context(), a, r.ID, "receipt"))
	runCode(t, p.PreparePublication(t.Context(), a, stateport.PublicationIntent{Publication: movingPublication(r)}), publicerr.Conflict)
	mustRun(t, p.BeginPurge(t.Context(), a, r.ID, "receipt"))
	mustRun(t, p.FinishPurge(t.Context(), a, r.ID, "receipt"))
	ch := observeChanges(t, p)
	mustRun(t, p.FinishPurge(t.Context(), a, r.ID, "receipt"))
	unchangedSignal(t, ch)
	mustRun(t, p.PreparePublication(t.Context(), a, stateport.PublicationIntent{Publication: movingPublication(r)}))
	mustRun(t, p.FinishPurge(t.Context(), a, r.ID, "receipt"))
}
