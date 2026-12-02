package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestServerLogReadReportsResolvedSelection(t *testing.T) {
	reader, run := realServerLogReader(t)
	path := run.Admission.Plan.Entries[0].Path
	saveReaderStep(t, reader, run, stepmodel.RunStep{Path: path, Name: "display-name", Status: stepmodel.StepFailed})
	captureFailedMain(t, reader, run)
	for _, step := range []string{"display-name", ""} {
		logs, err := reader.Read(t.Context(), run, apicontract.RunLogsArgs{ID: run.ID, Step: step})
		if err != nil || !logs.Selection.StepSet || logs.Selection.Step != path {
			t.Fatal("reader lost its resolved selection", logs, err)
		}
		raw, err := json.Marshal(logs)
		if err != nil || strings.Contains(string(raw), "Selection") {
			t.Fatal("internal selector appeared on the wire", string(raw), err)
		}
	}
}
