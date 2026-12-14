package api_test

import (
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

func TestTaskRequestDeadlineIsIndependentOfObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parent, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		outer, _ := parent.Deadline()
		var deadline time.Time
		seconds := 0
		f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
			c.Observations = &taskHooks{Create: func(ctx context.Context, _ apicontract.Caller, _ string, raw json.RawMessage) (apicontract.Task, error) {
				deadline, _ = ctx.Deadline()
				var args apicontract.RunWaitArgs
				if json.Unmarshal(raw, &args) != nil {
					t.Fatal("invalid Task arguments")
				}
				seconds = args.TimeoutS
				return apicontract.Task{TaskID: "observer-one", Status: "working"}, nil
			}}
		})
		w := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(w, taskWireRequest("tools/call", map[string]any{"name": "run_wait", "arguments": map[string]any{"id": "12345678", "timeout_s": 1}}, parent))
		assertSuccess(t, w)
		if outer.Sub(deadline) != 50100*time.Millisecond || seconds != 1 {
			t.Fatal("HTTP deadline replaced the observation deadline", outer.Sub(deadline), seconds)
		}
	})
}
