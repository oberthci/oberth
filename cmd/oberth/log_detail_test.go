package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestLogAccountingRequiresDetail(t *testing.T) {
	for _, detail := range []bool{false, true} {
		app, out, diagnostic := fixture(t, logDetailBindings())
		args := []string{"log", "run"}
		if detail {
			args = append(args, "--detail")
		}
		if code := app.run(t.Context(), args); code != 0 {
			t.Fatal(code, diagnostic.String())
		}
		for _, text := range []string{"Logs: physical run physical", "Retained: 918 body bytes, 13840 index bytes", "Allocated: 20480 bytes", "archive eligibility unknown", "accounting incomplete"} {
			if strings.Contains(out.String(), text) != detail {
				t.Fatalf("detail=%v accounting %q: %s", detail, text, out.String())
			}
		}
		for _, text := range []string{"step output", "exited with code 7", "first diagnostic", "second diagnostic", "oberth run get run", "run log byte limit reached", "capture incomplete", "log trimmed"} {
			if !strings.Contains(out.String(), text) {
				t.Fatalf("detail=%v missing evidence %q: %s", detail, text, out.String())
			}
		}
	}
}

func TestLogTimingRequiresDetailAndCaveatsOnce(t *testing.T) {
	for _, tc := range []struct {
		name        string
		args        []string
		timingSteps int
		second      bool
	}{
		{"plain", []string{"log", "run"}, 0, true},
		{"detail", []string{"log", "run", "--detail"}, 2, true},
		{"selected tail", []string{"log", "run", "first", "--tail", "--pattern", "output"}, 0, false},
		{"selected tail detail", []string{"log", "run", "first", "--tail", "--pattern", "output", "--detail"}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, out, diagnostic := fixture(t, logDetailBindings())
			if code := app.run(t.Context(), tc.args); code != 0 {
				t.Fatal(code, diagnostic.String())
			}
			text := out.String()
			checkLogTimingOutput(t, text, tc.timingSteps)
			if !strings.Contains(text, "first diagnostic") || strings.Contains(text, "second diagnostic") != tc.second || !strings.Contains(text, "oberth run get run") {
				t.Fatal("failure evidence, selection or next line changed", text)
			}
		})
	}
}

func checkLogTimingOutput(t *testing.T, text string, steps int) {
	t.Helper()
	caveats := 0
	if steps > 0 {
		caveats = 1
	}
	for _, caveat := range []string{"observation coverage may be incomplete", "Native attempt clocks are inconsistent", "Native container clocks are inconsistent", "Observation gaps remain unknown", "Some native timing evidence was not retained"} {
		if strings.Count(text, caveat) != caveats {
			t.Fatalf("caveat %q count != %d: %s", caveat, caveats, text)
		}
	}
	if strings.Count(text, "queued observed: unknown") != steps {
		t.Fatalf("timing facts count != %d: %s", steps, text)
	}
}

func TestLogJSONKeepsTimingAndAccounting(t *testing.T) {
	b := logDetailBindings()
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"log", "run", "--json"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var got apicontract.RunRecord
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err, out.String())
	}
	want := b.RunGet.Handler.(*fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]).Value
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Fatal("machine record changed", string(gotJSON), string(wantJSON))
	}
}

func logDetailBindings() apicontract.Bindings {
	b := fake.Bindings()
	var steps []stepmodel.RunStep
	for _, value := range timingRenderFixture()["steps"].([]any) {
		step := value.(map[string]any)
		name := step["name"].(string)
		steps = append(steps, stepmodel.RunStep{Path: name, Name: name, Status: stepmodel.StepFailed, DisplayReason: "exited with code 7", Detail: step["detail"].(string)})
	}
	usage := &logcontract.Usage{PhysicalRunID: "physical", Body: logcontract.StorageBytes{Logical: 918, Allocated: 4096}, Index: logcontract.StorageBytes{Logical: 13840, Allocated: 16384}, ProtectionReason: "archive eligibility unknown", Trimmed: true, CaptureLimited: true, CaptureReason: "run log byte limit reached", Incomplete: true}
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunFailed, Steps: steps, Next: nextFixture("oberth run get run")}, LogUsage: usage}}
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{Content: "step output\n", Usage: usage}}
	return b
}
