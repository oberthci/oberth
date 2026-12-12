package api_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/runlog"
)

// Serve the browser's rotation checkpoints through persisted capture and the
// real JSON transport. Intermediate native rotations deliberately go uncaptured.
func rotationLogExamples(t *testing.T) apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult] {
	t.Helper()
	const id = "19561956195619561956195619561956"
	directory := t.TempDir()
	snapshots := map[string]apicontract.LogResult{}
	entry := runlog.ContainerLog{NodeID: "vet", Step: "build", PodUID: "pod-vet", PodName: "held-pod", Namespace: "runs", Container: "main", Main: true}
	for i, source := range []string{"old failed log\n", "new\n", "new\ncycle 2 output\n"} {
		s, err := runlog.Open(t.Context(), directory, 64<<10)
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			entry.State = runlog.Following
			input := runlog.AssistCapture{Sequence: int64(i + 1), Banner: fmt.Sprintf("##### Oberth assist cycle %d\nresuming step\n", i+1), Source: io.NopCloser(strings.NewReader(source))}
			err = s.Assist(t.Context(), id, entry, input)
		} else {
			entry.State = runlog.Captured
			err = runlog.Archive(t.Context(), s, runlog.SourceCapture{RunID: id, Container: entry, Open: func(context.Context) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader(source)), nil
			}})
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		snapshots[fmt.Sprint(i)] = readRotationLogExample(t, directory, id, entry)
	}
	return func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			if strings.HasPrefix(q.ID, "2342000") {
				return logPaneOutput(q), nil
			}
			if q.ID == id {
				return snapshots[q.Step], nil
			}
			return apicontract.LogResult{Content: "Running the authored test command\nFAIL pkg/check 0.40s\nexpected status 200, received 500\n<script>this is log text</script>\n", Meta: logcontract.Meta{ScanComplete: true, BytesExact: true}}, nil
		}, nil
	}
}

func readRotationLogExample(t *testing.T, directory, id string, entry runlog.ContainerLog) apicontract.LogResult {
	t.Helper()
	s, err := runlog.Open(t.Context(), directory, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if entry.State == runlog.Following {
		if err := s.Track(t.Context(), id, []runlog.ContainerLog{entry}); err != nil {
			t.Fatal(err)
		}
	}
	body, meta, err := s.Read(t.Context(), id, runlog.ReadRequest{Selector: runlog.Selector{Step: "build"}})
	if err != nil {
		t.Fatal(err)
	}
	return apicontract.LogResult{Content: string(body), Meta: meta, Containers: []apicontract.Container{{NodeID: entry.NodeID, Container: entry.Container}}}
}
