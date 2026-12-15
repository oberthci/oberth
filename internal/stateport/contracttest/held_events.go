package contracttest

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func checkHeldEventFilters(t *testing.T, f RunFixture) {
	r := acceptOneRun(t, f, RunCase{ID: "held-events", Actor: "alice"})
	at := time.Date(2026, 1, 1, 0, 0, 0, 123, time.UTC)
	writes := []stateport.EventWrite{}
	for i, step := range []string{"", "other", "", "", "build's step"} {
		body, err := json.Marshal(model.HeldNotice{RunID: r.ID, Step: step, HeldSince: at})
		mustRun(t, err)
		writes = append(writes, stateport.EventWrite{Dedupe: fmt.Sprint("held-", i), Event: model.AgentEvent{Kind: string(model.EventRunHeld), Repo: r.Repo, RunID: r.ID, At: at, Data: body}})
	}
	writes[0].Event.At = at.Add(time.Nanosecond)
	mustRun(t, f.Emit(t.Context(), writes))
	mustRun(t, f.Emit(t.Context(), writes)) // Replay retains the same immutable identities.
	q := stateport.EventFilter{Repositories: []string{r.Repo}, RunIDs: []string{r.ID}, HeldStep: new(""), AtOrBefore: at.In(time.FixedZone("offset", 3600)), Limit: 2}
	page, err := f.Port.Events(t.Context(), q)
	mustRun(t, err)
	if len(page.Events) != 2 || page.Events[0].Data == nil || page.Events[1].At.After(at) {
		t.Fatal("step/time filter applied after page limit", page)
	}
	first, second := page.Events[0].ID, page.Events[1].ID
	q.After, q.Through = first, second
	page, err = f.Port.Events(t.Context(), q)
	mustRun(t, err)
	if len(page.Events) != 1 || page.Events[0].ID != second || page.HasMore {
		t.Fatal("filtered cursor escaped snapshot", page)
	}
	checkHeldEventIdentity(t, f, q, [2]int64{first, second})
}

func checkHeldEventIdentity(t *testing.T, f RunFixture, q stateport.EventFilter, ids [2]int64) {
	t.Helper()
	first, second := ids[0], ids[1]
	runIDs := q.RunIDs
	q.After, q.Through, q.Dedupe = 0, 0, "held-3"
	page, err := f.Port.Events(t.Context(), q)
	mustRun(t, err)
	if len(page.Events) != 1 || page.Events[0].ID != second {
		t.Fatal("exact dedupe did not select one identity", page)
	}
	q.RunIDs = []string{"foreign"}
	page, err = f.Port.Events(t.Context(), q)
	mustRun(t, err)
	if len(page.Events) != 0 {
		t.Fatal("dedupe escaped run scope", page)
	}
	q.RunIDs, q.Dedupe, q.HeldStep = runIDs, "", new("build's step")
	page, err = f.Port.Events(t.Context(), q)
	mustRun(t, err)
	if len(page.Events) != 1 || page.Events[0].ID == first || page.Events[0].ID == second {
		t.Fatal("quoted step was not bound literally", page)
	}
}
