package service_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldStdinServerBoundAndAuditPrivacy(t *testing.T) {
	for _, size := range []int{model.MaxHoldStdin, model.MaxHoldStdin + 1} {
		f := heldFixture(t)
		payload := "private-payload-canary" + strings.Repeat("x", size-len("private-payload-canary"))
		effects := 0
		f.holds.Execute = func(ctx context.Context, r stateport.Run, h model.LiveHold, q apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
			effects++
			if q.Stdin != payload {
				t.Fatal("payload changed")
			}
			checkInspectionAudit(ctx, t, f, h)
			return apicontract.ExecResult{}, nil
		}
		call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Argv: []string{"diagnose", "build"}, Reason: "diagnose build", Stdin: payload})
		if err == nil {
			_, err = call(t.Context())
		}
		checkHoldInputBound(t, size, effects, err)
		audit, marshalErr := json.Marshal(f.store.native.Audits())
		if marshalErr != nil || strings.Contains(string(audit), "private-payload-canary") {
			t.Fatal("stdin reached audit")
		}
		if err != nil && strings.Contains(err.Error(), "private-payload-canary") {
			t.Fatal("stdin reached refusal")
		}
	}
}

func checkHoldInputBound(t *testing.T, size, effects int, err error) {
	t.Helper()
	if size > model.MaxHoldStdin {
		if err == nil || !strings.Contains(err.Error(), "65536 bytes") || effects != 0 {
			t.Fatal("server input bound", err, effects)
		}
	} else if err != nil || effects != 1 {
		t.Fatal("server rejected bounded input", err, effects)
	}
}
