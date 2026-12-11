package service_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUnifiedRunLogsResolvesBothSelectors(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.seed(stepmodel.RunRunning)
	f.logs.ReadFunc = func(_ context.Context, r stateport.Run, q apicontract.RunLogsArgs) (apicontract.LogResult, error) {
		if !reflect.DeepEqual([]any{r.ID, q.ID, q.Step, q.SourceUID, q.SourceGeneration, q.Raw}, []any{runID, runID, "build", "cursor", new(int64(2)), true}) {
			t.Errorf("log selection/options changed: %+v %+v", r, q)
		}
		return apicontract.LogResult{Content: "selected"}, nil
	}
	for _, selector := range []string{`"id":"` + runID[:8] + `"`, `"sha":"` + head[:8] + `","repo":"` + repository + `"`} {
		var q apicontract.RunLogsArgs
		if err := json.Unmarshal([]byte(`{`+selector+`,"step":"build","source_uid":"cursor","source_generation":2,"raw":true}`), &q); err != nil {
			t.Fatal(err)
		}
		call, err := f.s.PrepareRunLogs(t.Context(), workerCaller(), q)
		out, err := execute(t.Context(), call, err)
		if err != nil || out.ID != runID || out.Content != "selected" {
			t.Errorf("selector %s: %+v %v", selector, out, err)
		}
	}
}
