package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestResumeInfrastructureAndInterruptedErrorsDoNotAuditRefusals(t *testing.T) {
	for _, cause := range []error{
		errors.New("private database failure"),
		publicerr.New(publicerr.Unavailable, "database unavailable", "Try again.", nil),
		publicerr.New(publicerr.Invariant, "database corrupt", "Restore the backup.", nil),
		publicerr.New(publicerr.InvalidTransition, "hold gone", "Request a new run.", context.Canceled),
		publicerr.New(publicerr.InvalidTransition, "hold gone", "Request a new run.", context.DeadlineExceeded),
	} {
		t.Run(cause.Error(), func(t *testing.T) {
			f := heldFixture(t)
			before := len(f.store.native.Audits())
			f.holds.ResumeFunc = func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error { return cause }
			if _, err := resumeLive(t, f, fixtureHold(runID)); !errors.Is(err, cause) {
				t.Fatal(err)
			}
			if f.store.Calls()["RefuseHold"] != 0 || len(f.store.native.Audits()) != before {
				t.Fatal("non-refusal audit written", f.store.Calls(), f.store.native.Audits())
			}
		})
	}
}

func TestResumeUnresolvedStepNeverReachesRefusalAudit(t *testing.T) {
	f := heldFixture(t)
	raw := strings.Repeat("x", 1<<20) + "\x00\n"
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, Step: raw, PodUID: "pod-uid", HoldGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = call(t.Context()); err == nil {
		t.Fatal("invalid selector resumed")
	}
	rows := f.store.native.Audits()
	if f.store.Calls()["RefuseHold"] != 1 {
		t.Fatal("missing selector refusal", f.store.Calls())
	}
	var got stateport.HoldAudit
	if err = json.Unmarshal([]byte(rows[len(rows)-1].Details), &got); err != nil || got.Step != "" || got.RefusalReason == "" {
		t.Fatal("unresolved selector leaked", got, err)
	}
}
