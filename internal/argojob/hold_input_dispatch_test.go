package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestChangedInputDispatchReturnsTypedRefusal(t *testing.T) {
	f := liveResume(t)
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "rerun" {
			return transport(ctx, q)
		}
		generation, id := frameIdentity(q.Command)
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		if err := json.NewEncoder(q.Err).Encode(map[string]any{"t": "refused", "generation": generation, "operation_id": id, "refusal": "hold_input_changed", "reason": "input artifact built changed during the hold"}); err != nil {
			return err
		}
		return fmt.Errorf("helper refused rerun")
	}
	err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
	p := publicerr.Classify(err)
	if err == nil || p.Code() != publicerr.InvalidTransition || p.ID != "hold_input_changed" || p.Reason() != "input artifact changed" || p.Detail != "input artifact built changed during the hold" || f.dispatches != 0 {
		t.Fatal("input change lost its typed refusal", err, p, f.dispatches)
	}
}
