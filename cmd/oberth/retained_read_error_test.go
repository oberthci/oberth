package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestRetainedReadErrorWithWaitingAttempt(t *testing.T) {
	for _, fault := range []string{"truncated", "missing"} {
		t.Run(fault, func(t *testing.T) {
			reader, run, body := waitingRetainedReader(t)
			q := apicontract.RunLogsArgs{ID: run.ID, Step: "build", Raw: true, Tail: new(true)}
			got, err := reader.Read(t.Context(), run, q)
			if err != nil || !strings.Contains(got.Content, "main output") {
				t.Fatal("fixture did not retain output", got, err)
			}
			switch fault {
			case "truncated":
				err = os.Truncate(body, 1)
			case "missing":
				err = os.Remove(body)
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err = reader.Read(t.Context(), run, q)
			if publicerr.Classify(err).Code() != publicerr.Unavailable || got.Content != "" {
				t.Fatal("waiting attempt hid a retained read error", got, err)
			}
		})
	}
}

func waitingRetainedReader(t *testing.T) (serverLogs, stateport.Run, string) {
	t.Helper()
	reader, run := realServerLogReaderFor(t, starterWorkflow(), strings.Repeat("d", 32))
	directory := t.TempDir()
	logs, err := runlog.Open(t.Context(), directory, 4096)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logs.Close() })
	reader.owner.c.logs = logs
	captureReaderContainers(t, reader, run)
	entry := runlog.ContainerLog{NodeID: "next", Step: run.Admission.Plan.Entries[0].Path, PodUID: "next-pod", PodName: "next", Namespace: "runs", Container: "main", Main: true, State: runlog.Waiting}
	if err := logs.Track(t.Context(), run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
	return reader, run, filepath.Join(directory, run.ID+".log")
}
