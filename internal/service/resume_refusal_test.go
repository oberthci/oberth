package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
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

func TestAcceptedResumeInternalFailureRecordsNoDispatch(t *testing.T) {
	f := heldFixture(t)
	failure := errors.New("private native transport error with credentials")
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		return failure
	}
	if _, err := resumeLive(t, f, fixtureHold(runID)); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	refusals := internalResumeRefusalAudits(t, f.store.native.Audits(), failure.Error())
	r, err := f.store.Run(t.Context(), runID)
	if err != nil || refusals != 1 || r.Assistance.Count != 0 || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Cause == "dispatch_unknown" {
		t.Fatal("internal refusal did not retain no-dispatch evidence", refusals, r.Assistance, err)
	}
}

func internalResumeRefusalAudits(t *testing.T, rows []model.AuditAction, private string) int {
	t.Helper()
	refusals := 0
	for _, row := range rows {
		if strings.Contains(row.Details, private) {
			t.Fatal("private failure leaked into audit")
		}
		var audit stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &audit) == nil && audit.Cycle != nil && audit.Cycle.Operation == "resume_refused" {
			refusals++
			if audit.RefusalReason != "resume unavailable" {
				t.Fatal(audit)
			}
		}
	}
	return refusals
}

func TestDispatchedInspectionRefusalIsKnown(t *testing.T) {
	f := heldFixture(t)
	failure := model.HoldGitInspectionError(model.HoldGitInspectionActive)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := acceptHeldDispatch(ctx, q); err != nil {
			return err
		}
		return failure
	}
	if _, err := resumeLive(t, f, fixtureHold(runID)); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Cause == "dispatch_unknown" {
		t.Fatal(r.Assistance, err)
	}
	for _, row := range f.store.native.Audits() {
		var audit stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &audit) == nil && audit.RefusalReason == failure.Reason() {
			return
		}
	}
	t.Fatal("matched refusal was not recorded")
}

func TestInternalResumeCancellationCountsRefusal(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			t.Run(fmt.Sprint(accepted, cause), func(t *testing.T) { checkInternalResumeCancellation(t, accepted, cause) })
		}
	}
}

func checkInternalResumeCancellation(t *testing.T, accepted bool, cause error) {
	t.Helper()
	f := heldFixture(t)
	failure := publicerr.New(publicerr.InvalidTransition, "assist source unavailable", "Read the server log.", cause)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if accepted {
			if _, err := q.BeforeResume(ctx); err != nil {
				return err
			}
		}
		return failure
	}
	if _, err := resumeLive(t, f, fixtureHold(runID)); !errors.Is(err, cause) {
		t.Fatal(err)
	}
	count := 0
	for _, row := range f.store.native.Audits() {
		var audit stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &audit) == nil && audit.RefusalReason == "assist source unavailable" {
			count++
		}
	}
	if count != 1 {
		t.Fatal("internal cancellation refusals", count)
	}
	checkInternalCancellationStats(t, f)
}

func checkInternalCancellationStats(t *testing.T, f *fixture) {
	t.Helper()
	statsCall, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), apicontract.RunHoldStatsArgs{ID: runID, Until: at().Add(time.Second).Format(time.RFC3339Nano)})
	if err != nil {
		t.Fatal(err)
	}
	stats, err := statsCall(t.Context())
	if err != nil || len(stats.Totals.Refusals) != 1 || stats.Totals.Refusals[0] != (model.AssistReasonCount{Reason: "assist source unavailable", Count: 1}) {
		t.Fatal("refusal absent from hold stats", stats.Totals.Refusals, err)
	}
}

func TestCallerCancelledResumeDoesNotCountRefusal(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) { checkCallerCancelledResume(t, accepted) })
	}
}

func checkCallerCancelledResume(t *testing.T, accepted bool) {
	t.Helper()
	f := heldFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if accepted {
			if _, err := q.BeforeResume(ctx); err != nil {
				return err
			}
		}
		cancel()
		return publicerr.New(publicerr.InvalidTransition, "assist source unavailable", "Read the server log.", context.Canceled)
	}
	h := fixtureHold(runID)
	call, err := f.s.PrepareRunResume(ctx, workerCaller(), apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = call(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, row := range f.store.native.Audits() {
		var audit stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &audit) == nil && audit.RefusalReason != "" {
			t.Fatal("client interruption counted as refusal", row)
		}
	}
}

func TestBareInternalResumeCancellationCountsRefusal(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprint(accepted), func(t *testing.T) {
			checkBareInternalCancellation(t, accepted)
		})
	}
}

func checkBareInternalCancellation(t *testing.T, accepted bool) {
	t.Helper()
	f := heldFixture(t)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if accepted {
			if _, err := q.BeforeResume(ctx); err != nil {
				return err
			}
		}
		return context.Canceled
	}
	if _, err := resumeLive(t, f, fixtureHold(runID)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	count := 0
	for _, row := range f.store.native.Audits() {
		var audit stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &audit) == nil && audit.RefusalReason == "resume unavailable" {
			count++
		}
	}
	if count != 1 {
		t.Fatal("missing internal cancellation", count)
	}
}
