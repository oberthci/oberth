package main

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunningTailSnapshotDropsOldSource(t *testing.T) {
	for _, change := range []string{"log_source_changed", "log_source_identity", "generation"} {
		t.Run(change, func(t *testing.T) { checkTailSourceReplacement(t, change) })
	}
}

func checkTailSourceReplacement(t *testing.T, change string) {
	t.Helper()
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepRunning}}}}}
	reads, closes := 0, 0
	b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) {
			page := apicontract.LogResult{Containers: []apicontract.Container{{NodeID: "node", Container: "main"}}, Meta: logcontract.Meta{Follow: true}}
			if q.SourceClose {
				closes++
				return page, nil
			}
			if q.SourceOffset == nil {
				return page, nil
			}
			reads++
			if reads == 2 && change != "generation" {
				problem := publicerr.New(publicerr.Conflict, "Log source changed.", "Read again.", nil)
				problem.ID = change
				return page, problem
			}
			page.Meta.SourceUID = "pod~cursor"
			if reads == 1 {
				page.Content, page.Meta.HasMore = "old source\n", true
			} else {
				page.Content, page.Meta.FollowGeneration = "new source\n", 1
				page.Meta.Follow = false
			}
			page.Meta.SourceOffset = int64(len(page.Content))
			return page, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"log", "run", "build", "--tail", "--limit", "2"}); code != 0 || diagnostic.Len() != 0 || closes == 0 {
		t.Fatal(code, out.String(), diagnostic.String(), reads, closes)
	}
	checkTailReplacementOutput(t, out.String())
}

func checkTailReplacementOutput(t *testing.T, output string) {
	t.Helper()
	if strings.Contains(output, "old source") || strings.Count(output, "new source\n") != 1 || strings.Contains(output, "Log source changed") {
		t.Fatal(output)
	}
}
