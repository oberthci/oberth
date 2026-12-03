package main

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestLogPreservesPermissionRefusal(t *testing.T) {
	for _, stage := range []string{"run", "logs", "after renewal"} {
		t.Run(stage, func(t *testing.T) {
			b := fake.Bindings()
			refused := publicerr.New(publicerr.Forbidden, "This operation requires more authority.", "Use an identity authorized for this operation.", nil)
			getCalls, logCalls := 0, 0
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
				getCalls++
				if stage == "after renewal" && getCalls == 1 {
					return apicontract.RunRecord{}, publicerr.New(publicerr.Forbidden, "Caller credentials are invalid.", "Reconnect with a current bearer or verified client certificate.", nil)
				}
				if stage != "logs" {
					return apicontract.RunRecord{}, refused
				}
				return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunPassed, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}}}}, nil
			}}
			b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Run: func(context.Context) (apicontract.LogResult, error) {
				logCalls++
				return apicontract.LogResult{}, refused
			}}
			app, out, diagnostic := fixture(t, b)
			code := app.run(t.Context(), []string{"log", "12345678", "build"})
			wantOut := ""
			if stage == "logs" {
				wantOut = "== build ==\n"
			}
			if code != 1 || diagnostic.String() != refused.Reason()+"\n"+refused.Remedy()+"\n" || out.String() != wantOut {
				t.Fatal("permission refusal became a connection failure", code, diagnostic.String(), out.String())
			}
			checkLogRefusalCalls(t, stage, getCalls, logCalls)
		})
	}
}

func checkLogRefusalCalls(t *testing.T, stage string, getCalls, logCalls int) {
	t.Helper()
	wantGet, wantLog := 1, 0
	if stage == "after renewal" {
		wantGet = 2
	}
	if stage == "logs" {
		wantLog = 1
	}
	if getCalls != wantGet || logCalls != wantLog {
		t.Fatal("permission refusal retried", getCalls, logCalls)
	}
}
