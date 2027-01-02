package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/schedule"
)

func offlineResult(t *testing.T, path, data string, args ...string) (int, string, string) {
	t.Helper()
	app, out, diag := fixture(t, fake.Bindings())
	app.directory = t.TempDir()
	file := filepath.Join(app.directory, path)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	code := app.run(t.Context(), append([]string{"validate", path}, args...))
	return code, out.String(), diag.String()
}

func TestOfflineScheduleFile(t *testing.T) {
	const good = "schedules:\n- name: daily\n  cron: '0 1 * * *'\n  file: .oberth/demo.yaml\n"
	for _, tc := range []struct {
		name, doc string
		ok        bool
	}{
		{"valid", good, true},
		{"notify without file", "schedules:\n- name: nightly\n  cron: '0 2 * * *'\n  notify: {issueOnFailure: true}\n", false},
		{"notify build file", good + "  notify: {issueOnFailure: true}\n" + "- name: nightly\n  cron: '0 2 * * *'\n  file: .oberth/build.yaml\n  notify: {issueOnFailure: true}\n", false},
		{"cron", good + "- name: bad\n  cron: 'oops'\n", false},
		{"unknown", good + "  what: field\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, diag := offlineResult(t, "repo/"+schedule.FileName, tc.doc, "-o", "json")
			var v validationResult
			if err := json.Unmarshal([]byte(out), &v); err != nil || v.OK != tc.ok || v.Plan != nil || (code == 0) != tc.ok || (!tc.ok && len(v.Refusals) == 0) {
				t.Fatal(code, out, diag, err)
			}
			if tc.name == "cron" && !strings.Contains(v.Detail, "bad") {
				t.Fatal(v.Detail)
			}
		})
	}
}

func TestOfflineScheduleCronDetail(t *testing.T) {
	const good = "schedules:\n- name: daily\n  cron: '0 1 * * *'\n"
	code, _, diag := offlineResult(t, schedule.FileName, good+"- name: bad\n  cron: 'oops'\n")
	if code != 1 || !strings.Contains(diag, "cron") || !strings.Contains(diag, "bad") {
		t.Fatal(code, diag)
	}
}
func TestOfflineScheduleWorkflow(t *testing.T) {
	stamp := strings.Replace(starterWorkflow(), "echo build passed", "echo {{workflow.parameters.oberth-ref}} {{workflow.parameters.oberth-sha}} {{workflow.parameters.oberth-schedule}}", 1)
	meta := strings.Replace(starterWorkflow(), "  entrypoint:", "  podMetadata:\n    labels: {id: '{{workflow.name}}'}\n  entrypoint:", 1)
	defaults := strings.Replace(starterWorkflow(), "  entrypoint:", "  templateDefaults:\n    container: {env: [{name: ID, value: '{{workflow.name}}'}]}\n  entrypoint:", 1)
	for _, tc := range []struct{ name, doc, path string }{
		{"scheduled parameters", stamp, ""},
		{"pod metadata", meta, "spec.podMetadata"},
		{"template defaults", defaults, "spec.templateDefaults"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const name = ".oberth/demo.yaml"
			code, out, diag := offlineResult(t, name, tc.doc, "--schedule", "daily", "--effective", "-o", "json")
			var v validationResult
			if err := json.Unmarshal([]byte(out), &v); err != nil || v.OK != (tc.path == "") || (code == 0) != v.OK {
				t.Fatal(code, out, diag, err)
			}
			if tc.path != "" && (!strings.Contains(out, "schedule field must be literal") || !strings.Contains(out, tc.path)) {
				t.Fatal(out)
			}
			if v.OK && len(v.Effective) == 0 {
				t.Fatal("effective templates lost")
			}
			code, out, diag = offlineResult(t, name, tc.doc)
			if (code == 0) != (tc.path != "") {
				t.Fatal(code, out, diag)
			}
		})
	}
}
func TestOfflineScheduleRejectsInvalidUse(t *testing.T) {
	for _, tc := range []struct{ path, entry string }{
		{".oberth/build.yaml", ""}, {".oberth/build.yaml", "bad name"}, {".oberth/release.yaml", "daily"}, {schedule.FileName, "daily"},
	} {
		if code, _, diag := offlineResult(t, tc.path, starterWorkflow(), "--schedule", tc.entry); code == 0 {
			t.Fatal(tc, diag)
		}
	}
}
func TestValidateShowsArgoCallerByDefault(t *testing.T) {
	const doc = `apiVersion: argoproj.io/v1alpha1
kind: Workflow
spec:
  entrypoint: demo
  templates:
    - name: demo
      steps:
        - - {name: demo-vs, template: journey}
    - name: journey
      inputs: {parameters: [{name: plan}]}
      container: {image: example.test/demo:1, command: [echo]}
`
	for _, flags := range [][]string{nil, {"--detail"}} {
		code, _, diag := offlineResult(t, "workflow.yaml", doc, flags...)
		diag = strings.Join(strings.Fields(diag), " ")
		if code != 1 || !strings.Contains(diag, `steps[0]["demo-vs"]`) || strings.Count(diag, "inputs.parameters.plan was not supplied") != 1 {
			t.Fatal(code, diag)
		}
	}
}

func TestOfflineScheduleNotificationLimits(t *testing.T) {
	for _, tc := range []struct {
		path, doc string
		flags     []string
	}{
		{schedule.FileName, "schedules:\n- name: nightly\n  cron: '0 2 * * *'\n  file: .oberth/nightly.yaml\n  notify: {outcome: {step: missing, parameter: missing}}\n", nil},
		{".oberth/nightly.yaml", starterWorkflow(), []string{"--schedule", "nightly"}},
	} {
		code, out, diag := offlineResult(t, tc.path, tc.doc, append(tc.flags, "-o", "json")...)
		var result validationResult
		if err := json.Unmarshal([]byte(out), &result); err != nil || code != 0 {
			t.Fatal(code, out, diag, err)
		}
		found := false
		for _, need := range result.Needs {
			if strings.Contains(need.Path, "notify") {
				found = true
			}
		}
		if !found {
			t.Fatal("notification check silently omitted", out)
		}
		code, out, diag = offlineResult(t, tc.path, tc.doc, tc.flags...)
		if code != 0 || !strings.Contains(out, "Not checked offline:") || !strings.Contains(out, "notify") {
			t.Fatal(code, out, diag)
		}
	}
}
