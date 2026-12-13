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
	if err := reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(strings.Repeat("ordinary output\n", 201)))}); err != nil {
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

func TestFailureSearchHintNeedsCutTailWithoutEvidence(t *testing.T) {
	request := runlog.ReadRequest{EarlierFailures: true, Filter: runlog.Filter{Tail: true}}
	cases := []struct {
		name, body string
		meta       runlog.Meta
		want       bool
	}{
		{"cut ordinary tail", "ordinary output\n", runlog.Meta{Truncated: true}, true},
		{"complete tail", "ordinary output\n", runlog.Meta{}, false},
		{"earlier failures", "ordinary output\n", runlog.Meta{Truncated: true, Detail: "Earlier failure lines:\n--- FAIL: TestEarlier"}, false},
		{"native reason", "ordinary output\n", runlog.Meta{Truncated: true, Reason: "exited with code 7"}, false},
		{"native detail at bound", "ordinary output\n", runlog.Meta{Truncated: true, Detail: strings.Repeat("diagnosis", 512)}, false},
		{"live preview", "ordinary output\n", runlog.Meta{Truncated: true, LivePreview: true, Reason: "live container output"}, true},
		{"live diagnosis", "ordinary output\n", runlog.Meta{Truncated: true, LivePreview: true, Reason: "live container output", Detail: "native diagnosis"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := failureSearchNeeded(request, []byte(tc.body), tc.meta, nil); got != tc.want {
				t.Fatal("wrong fallback hint decision", got, tc.want)
			}
		})
	}
	for _, marker := range []string{"--- FAIL: TestVisible", "FAIL\texample/pkg", "panic: failed", "FAILED build", "Error: missing file", "error: missing file"} {
		if failureSearchNeeded(request, []byte(marker+"\n"), runlog.Meta{Truncated: true}, nil) {
			t.Fatal("visible failure gained a search hint", marker)
		}
	}
	request.Filter.Pattern = "failure"
	if failureSearchNeeded(request, nil, runlog.Meta{Truncated: true}, nil) {
		t.Fatal("explicit search gained another search hint")
	}
	request.Filter.Pattern = ""
	request.EarlierFailures = false
	if failureSearchNeeded(request, nil, runlog.Meta{Truncated: true}, nil) {
		t.Fatal("unselected failure gained a hint")
	}
}

func TestFailureTailKeepsVisibleEvidenceAndCompleteOutput(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		limit        int
	}{
		{"visible failure", "ordinary output\n--- FAIL: TestVisible\n", 1},
		{"complete ordinary output", "ordinary output\n", 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader, run := realServerLogReaderFor(t, starterWorkflow(), "19131913191319131913191319131915")
			projectFailedMain(t, reader, run)
			entry := runlog.ContainerLog{NodeID: "node", Step: run.Admission.Plan.Entries[0].Path, PodUID: "pod-uid", PodName: "pod", Namespace: "runs", Container: "main", Main: true}
			reservation, err := reader.owner.c.logs.Reserve(t.Context(), run.ID, entry)
			if err != nil {
				t.Fatal(err)
			}
			if err := reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(tc.output))}); err != nil {
				t.Fatal(err)
			}
			page, err := reader.Read(t.Context(), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build", Tail: new(true), Limit: new(tc.limit)})
			if err != nil || page.Meta.Detail != "" {
				t.Fatal("visible or complete output gained a failure search", page, err)
			}
		})
	}
}
