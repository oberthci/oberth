package service_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestObservationBudgetSharesToolsAndRenewedCredentials(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	first := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	for range 62 {
		createObservation(t, f, "events_wait", apicontract.EventsWaitArgs{})
	}
	renewed := workerCaller()
	renewed.Actor.Fingerprint, renewed.CredentialID = "renewed", "new-credential"
	f.store.Actors[renewed.Actor.Fingerprint] = renewed.Actor
	raw, _ := json.Marshal(apicontract.RunWaitArgs{ID: runID})
	_, err := f.s.CreateTask(t.Context(), renewed, "run_wait", raw)
	requireCode(t, err, publicerr.Unavailable)
	if publicerr.Classify(err).Reason() != "Identity observation limit reached." {
		t.Fatal(err)
	}
	if _, err := f.s.ReadTask(t.Context(), renewed, first.TaskID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.CreateTask(t.Context(), renewed, "run_wait", raw); err != nil {
		t.Fatal("cancelled Task retained its share", err)
	}
}
