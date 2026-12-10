package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestMissingPriorityPublicViewsAndLogs(t *testing.T) {
	for cause, kind := range map[string]string{"missing_priority_class": "PriorityClass"} {
		t.Run(cause, func(t *testing.T) { checkMissingObjectPublicViews(t, cause, kind) })
	}
}

func checkMissingObjectPublicViews(t *testing.T, cause, kind string) {
	t.Helper()
	f := setup(t)
	r := f.seed("failed")
	r.DisplayReason, r.Detail = kind+` "fast" not found`, "opaque-SENTINEL"
	r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "node", Cause: cause, ResourceName: "fast", NativeUID: "private-SENTINEL", ResourceLimit: "value-SENTINEL", Constraints: []string{"private-SENTINEL"}}
	step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepFailed, DisplayReason: r.DisplayReason, Detail: r.Detail, Diagnostic: r.Diagnostic.Clone()}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{step})
	get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	list, err := f.s.RunList(t.Context(), caller(), viewQuery{})
	if err != nil {
		t.Fatal(err)
	}
	wait, err := f.s.RunWait(t.Context(), caller(), viewQuery{ID: r.ID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	meta := service.NativeLogMeta(step, logcontract.Meta{})
	for _, reason := range []string{get.DisplayReason, get.Steps[0].DisplayReason, list.Runs[0].DisplayReason, wait.Run.DisplayReason, meta.Reason} {
		if reason != r.DisplayReason {
			t.Fatal("named reason lost in public views", reason)
		}
	}
	for _, value := range []any{get, list, wait, meta} {
		assertMissingObjectDisclosure(t, value)
	}
}

func assertMissingObjectDisclosure(t *testing.T, value any) {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "SENTINEL") || !strings.Contains(string(body), "not found") || !strings.Contains(string(body), "Correct the workflow reference") {
		t.Fatalf("missing object lost its safe reason/remedy: %s", body)
	}
}

func TestMissingPriorityRejectsOpaqueNames(t *testing.T) {
	for _, d := range []*stepmodel.NativeDiagnostic{nil,
		{Source: "foreign", Cause: "missing_priority_class", ResourceName: "private"},
		{Source: "node", Cause: "missing_priority_class", ResourceName: "private\nvalue=SENTINEL"},
		{Source: "node", Cause: "missing_unknown", ResourceName: "private"},
	} {
		meta := service.NativeLogMeta(stepmodel.RunStep{DisplayReason: `PriorityClass "private" not found`, Detail: "value=SENTINEL", Diagnostic: d}, logcontract.Meta{})
		if strings.Contains(meta.Reason+meta.Detail, "private") || strings.Contains(meta.Reason+meta.Detail, "SENTINEL") {
			t.Fatal("untrusted native reference disclosed", meta)
		}
	}
}

func TestMissingPriorityNamesStayInsideVisibleRuns(t *testing.T) {
	f := setup(t)
	r := f.seed("failed")
	r.Repo = "private/team/widget"
	r.DisplayReason, r.Detail = `PriorityClass "private-name" not found`, "value=SENTINEL"
	r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "node", Cause: "missing_priority_class", ResourceName: "private-name"}
	f.store.native.SeedRun(r)
	get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err == nil || get.ID != "" {
		t.Fatal("hidden run disclosed", get, err)
	}
	wait, err := f.s.RunWait(t.Context(), caller(), viewQuery{ID: r.ID}, 0)
	if err == nil || wait.Run != nil {
		t.Fatal("hidden run disclosed by wait", wait, err)
	}
	list, err := f.s.RunList(t.Context(), caller(), viewQuery{})
	if err != nil || len(list.Runs) != 0 {
		t.Fatal("hidden run disclosed by list", list, err)
	}
}

func TestMissingPriorityFactCannotReplacePassedReason(t *testing.T) {
	step := stepmodel.RunStep{DisplayReason: "passed", Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", Cause: "missing_priority_class", ResourceName: "old"}}
	if meta := service.NativeLogMeta(step, logcontract.Meta{}); meta.Reason != "passed" {
		t.Fatal("stale missing-object fact replaced current phase", meta)
	}
}

func TestMissingPriorityEventCannotDiscloseOpaqueName(t *testing.T) {
	f := setup(t)
	r := f.seed("failed")
	f.store.native.SeedEvent(model.AgentEvent{Repo: repository, RunID: r.ID, Kind: "run.finished", Summary: `PriorityClass "private-name" not found`, Data: json.RawMessage(`{"secret":"value-SENTINEL"}`)})
	events, err := f.s.EventsSince(t.Context(), caller(), eventsInput{})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "private-name") || strings.Contains(string(body), "SENTINEL") {
		t.Fatal("opaque event disclosed native name or value", string(body))
	}
	if len(events.Events) != 1 || events.Events[0].Summary != "PriorityClass not found" {
		t.Fatal("known event cause was replaced by a generic completion", string(body))
	}
}
