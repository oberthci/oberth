package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
)

const (
	scanFailureReason = "hold scan unavailable; retry resume"
	scanFailureDetail = "open /proc/42/stat (euid=1000): permission denied"
)

func TestPublicFrozenHoldScanFailure(t *testing.T) {
	f := newHeldStatusFixture(t)
	dispatches := configureFrozenScanFailure(f)
	pods := f.config.Pods.(*argofake.Pods)
	f.pickUp(t)
	step := f.run.Admission.Plan.Entries[0].Path
	resume := []string{"run", "resume", f.run.ID, "--step", step, "--pod-uid", string(pods.Object.UID), "--hold-generation", "1", "--detail"}
	if _, diagnostic, code := runAgreementCLI(t, f, resume); code != 1 || !strings.Contains(diagnostic, model.HoldAbandonRemedy) || !strings.Contains(diagnostic, scanFailureReason) || !strings.Contains(diagnostic, scanFailureDetail) || *dispatches != 1 {
		t.Fatal("forced scan failure lost CLI detail", code, diagnostic, *dispatches)
	}
	f.observe(t)
	checkFrozenScanViews(t, f)
	for _, words := range [][]string{resume, {"run", "hold", "exec", "--id", f.run.ID, "--step", step, "--argv", `["true"]`}} {
		_, diagnostic, code := runAgreementCLI(t, f, words)
		if code != 1 || !strings.Contains(diagnostic, scanFailureReason) || !strings.Contains(diagnostic, model.HoldAbandonRemedy) {
			t.Fatal("dead hold action lost refusal", code, diagnostic)
		}
	}
	if *dispatches != 1 {
		t.Fatal("dead hold retried dispatch", *dispatches)
	}
	if _, diagnostic, code := runAgreementCLI(t, f, []string{"run", "hold", "release", "--id", f.run.ID, "--step", step, "--category", "refused"}); code != 0 {
		t.Fatal("dead hold could not be abandoned", code, diagnostic)
	}
}

func configureFrozenScanFailure(f *heldStatusFixture) *int {
	pods := f.config.Pods.(*argofake.Pods)
	failed, dispatches := false, 0
	original := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		_, id := publicReleaseIdentity(q.Command)
		frame := map[string]any{"t": "held", "generation": 1, "operation_id": id, "original_exit": 7, "heldSince": f.owner.c.clock.Now(), "offered_at": f.owner.c.clock.Now(), "ttl": 1200, "remaining_ms": 60000}
		switch q.Command[1] {
		case "status":
			if failed {
				frame["refusal"], frame["reason"], frame["detail"] = "hold_processes_remain", scanFailureReason, scanFailureDetail
				frame["remedy"] = model.HoldAbandonRemedy
			}
		case "capture":
			if err := json.NewEncoder(q.Out).Encode(assistpatch.Capture{}); err != nil {
				return err
			}
			frame["t"] = "exit"
		case "rerun":
			dispatches++
			failed = true
			frame["remedy"] = model.HoldAbandonRemedy
			frame["t"], frame["refusal"], frame["reason"], frame["detail"] = "refused", "hold_processes_remain", scanFailureReason, scanFailureDetail
		case "release":
			frame["t"] = "closed"
		default:
			return original(ctx, q)
		}
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(frame)
	}
	return &dispatches
}

func checkFrozenScanViews(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	server := liveLogAPI(t, f.svc.Bindings())
	checkFrozenScanRow(t, f, heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID}))
	out, diagnostic, code := runAgreementCLI(t, f, []string{"run", "hold", "list", f.run.ID, "--json"})
	if code != 0 {
		t.Fatal(code, diagnostic)
	}
	checkFrozenScanRow(t, f, []byte(out))
	out, diagnostic, code = runAgreementCLI(t, f, []string{"run", "hold", "list", f.run.ID})
	if code != 0 || !strings.Contains(out, scanFailureReason) || !strings.Contains(out, scanFailureDetail) || !strings.Contains(out, model.HoldAbandonRemedy) {
		t.Fatal("CLI hold list hid scan refusal", code, out, diagnostic)
	}
	request := httptest.NewRequest("GET", "/api/runs/"+f.run.ID+"?view=dashboard", nil)
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if reply.Code != 200 {
		t.Fatal(reply.Code, reply.Body.String())
	}
	checkFrozenScanRow(t, f, reply.Body.Bytes())
	checkAgreementRunView(t, reply.Body.Bytes(), scanFailureReason)
}

func checkFrozenScanRow(t *testing.T, f *heldStatusFixture, raw []byte) {
	t.Helper()
	h := publicAgreementHold(t, raw, string(f.config.Pods.(*argofake.Pods).Object.UID))
	if h.Actionable || h.AvailabilityUnknown || h.Reason != scanFailureReason || h.Detail != scanFailureDetail || h.Remedy != model.HoldAbandonRemedy || len(h.Reason) > 40 {
		t.Fatal("dead hold advertised as actionable or hid cause/remedy", h)
	}
}
