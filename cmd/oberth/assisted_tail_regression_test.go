package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

// These eight tail read shapes pin the v0.30.32 replies, including the retained
// pending reply when an armed container is running rather than held.
func TestAssistedTailReleaseReadShapes(t *testing.T) {
	t.Parallel()
	for _, held := range []bool{false, true} {
		for _, raw := range []bool{false, true} {
			for _, named := range []bool{false, true} {
				t.Run(fmt.Sprintf("held=%t/raw=%t/named=%t", held, raw, named), func(t *testing.T) {
					checkAssistedTailReadShape(t, held, raw, named)
				})
			}
		}
	}
}

func checkAssistedTailReadShape(t *testing.T, held, raw, named bool) {
	t.Helper()
	reader, run, pods, _ := liveServerLogReader(t)
	pods.Object.Status.ContainerStatuses[0].Ready = held
	bindings := fake.Bindings()
	bindings.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(ctx context.Context) (apicontract.LogResult, error) { return reader.Read(ctx, run, q) }, nil
	})
	q := apicontract.RunLogsArgs{ID: run.ID, Tail: new(true), Raw: raw}
	if named {
		q.Step = "build"
	}
	payload := heldStatusTool(t, liveLogAPI(t, bindings), "run_logs", q)
	var got apicontract.LogResult
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	assertAssistedTailReply(t, got, pods, held && !raw)
}

func assertAssistedTailReply(t *testing.T, got apicontract.LogResult, pods *liveLogPods, preview bool) {
	t.Helper()
	want := ""
	if preview {
		want = pods.text
	}
	if got.Content != want || got.Meta.LivePreview != preview || !got.Meta.Follow || len(got.Containers) != 1 || got.Containers[0].Container != "main" || pods.Opens != map[bool]int{false: 0, true: 1}[preview] {
		t.Fatal("tail changed the released read shape", got, pods.Opens)
	}
	if !preview && got.Meta.Reason != "step is running" {
		t.Fatal("running tail lost the released pending reply", got)
	}
}
