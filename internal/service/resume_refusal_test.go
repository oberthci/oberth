package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/publicerr"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAcceptedResumeRefusalRecordsNoDispatch(t *testing.T) {
	f := heldFixture(t)
	failure := publicerr.New(publicerr.InvalidTransition, "deadline passed after acceptance", "Request a new run.", nil)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		return failure
	}
	if _, err := resumeLive(t, f, fixtureHold(runID)); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil || r.Assistance.Count != 0 || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Cause == "dispatch_unknown" {
		t.Fatal("refused after accept, no dispatch was not recorded", r.Assistance, err)
	}
	checkResumeRefusalAudit(t, f.store.native.Audits())
	if f.store.Calls()["RefuseHold"] != 0 {
		t.Fatal("accepted refusal was recorded twice", f.store.Calls())
	}
}

func checkResumeRefusalAudit(t *testing.T, rows []model.AuditAction) {
	t.Helper()
	found := false
	for _, row := range rows {
		var audit stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &audit) == nil && audit.Cycle != nil && audit.Cycle.Operation == "resume_refused" && strings.HasPrefix(audit.Reason, "refused after accept, no dispatch: ") && audit.RefusalReason == "deadline passed after acceptance" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing no-dispatch refusal audit")
	}
}

func acceptHeldDispatch(ctx context.Context, q service.HoldResumption) (string, error) {
	id, err := q.BeforeResume(ctx)
	if err != nil {
		return id, err
	}
	return id, q.BeforeDispatch(ctx)
}
