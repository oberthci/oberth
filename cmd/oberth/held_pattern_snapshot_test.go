package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHeldPatternLogIsFiniteUnlessFollowExplicit(t *testing.T) {
	for _, follow := range []bool{false, true} {
		b := fake.Bindings()
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "test", Name: "test", Status: stepmodel.StepHeld}}}}}
		b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{Content: "--- FAIL: TestExample\n", Meta: logcontract.Meta{Follow: true, LivePreview: true}}}
		app, out, diagnostic := fixture(t, b)
		waits := 0
		app.config.Wait = func(context.Context, time.Duration) error { waits++; return errors.New("test stopped explicit wait") }
		args := []string{"log", "deadbeef", "test", "--pattern", "FAIL"}
		if follow {
			args = append(args, "--follow")
		}
		code := app.run(t.Context(), args)
		if !strings.Contains(out.String(), "--- FAIL: TestExample") || !follow && (code != 0 || waits != 0) || follow && (code != 1 || waits != 1) {
			t.Fatal("wrong held snapshot/follow", follow, code, waits, out.String(), diagnostic.String())
		}
	}
}
