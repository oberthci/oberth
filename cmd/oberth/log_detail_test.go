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
	for _, selection := range []string{"", "first"} {
		for _, detail := range []bool{false, true} {
			app, out, diagnostic := fixture(t, logDetailBindings())
			args := []string{"log", "run"}
			if selection != "" {
				args = append(args, selection, "--tail", "--pattern", "output")
			}
			if detail {
				args = append(args, "--detail")
			}
			if code := app.run(t.Context(), args); code != 0 {
				t.Fatal(code, diagnostic.String())
			}
			for _, caveat := range []string{"observation coverage may be incomplete", "Native attempt clocks are inconsistent", "Native container clocks are inconsistent", "Observation gaps remain unknown", "Some native timing evidence was not retained"} {
				want := 0
				if detail {
					want = 1
				}
				if strings.Count(out.String(), caveat) != want {
					t.Fatalf("selection=%q detail=%v caveat %q count != %d: %s", selection, detail, caveat, want, out.String())
				}
			}
			want := 0
			if detail {
				want = 2
				if selection != "" {
					want = 1
				}
			}
			if strings.Count(out.String(), "queued observed: unknown") != want {
				t.Fatalf("selection=%q detail=%v timing facts: %s", selection, detail, out.String())
			}
			if !strings.Contains(out.String(), "first diagnostic") || strings.Contains(out.String(), "second diagnostic") != (selection == "") || !strings.Contains(out.String(), "oberth run get run") {
				t.Fatal("failure evidence, selection or next line changed", out.String())
			}
		}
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
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunFailed, Steps: steps, Next: "oberth run get run"}, LogUsage: usage}}
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{Content: "step output\n", Usage: usage}}
	return b
}
