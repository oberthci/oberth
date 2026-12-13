package main

import (
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
)

func TestFailureTailPrintsExactSearchCommand(t *testing.T) {
	reader, run := realServerLogReaderFor(t, starterWorkflow(), "19131913191319131913191319131913")
	projectFailedMain(t, reader, run)
	entry := runlog.ContainerLog{NodeID: "node", Step: run.Admission.Plan.Entries[0].Path, PodUID: "pod-uid", PodName: "pod", Namespace: "runs", Container: "main", Main: true}
	reservation, err := reader.owner.c.logs.Reserve(t.Context(), run.ID, entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("--- FAIL: TestExample\n" + strings.Repeat("PASS\n", 200)))}); err != nil {
		t.Fatal(err)
	}
	page, err := reader.Read(t.Context(), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build", Tail: new(true), Limit: new(2)})
	want := "oberth log " + run.ID + " build --pattern 'FAIL|FAILED|panic:|Error:|error:'"
	if err != nil || !strings.Contains(page.Meta.Detail, want) || !strings.Contains(logPageDetail(page), want) {
		t.Fatal("missing actionable failure search", page, err)
	}
}

func TestFailedTailCLIPrintsFailureSearch(t *testing.T) {
	reader, run := realServerLogReaderFor(t, starterWorkflow(), "19131913191319131913191319131913")
	projectFailedMain(t, reader, run)
	captureFailedMain(t, reader, run)
	app, out, diagnostic := fixture(t, failedMainLogService(t, reader).Bindings())
	code := app.run(t.Context(), []string{"log", run.ID, "build", "--tail", "--limit", "1"})
	if code != 0 || !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "Failure search: oberth log "+run.ID+" build --pattern") {
		t.Fatal("plain failed tail omitted its search", code, out.String(), diagnostic.String())
	}
}
