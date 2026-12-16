package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/api/fake"
	"sigs.k8s.io/yaml"
)

func TestValidateRepairTimeAdvisory(t *testing.T) {
	for _, run := range []int{4799, 4800, 4801} {
		for _, jsonOutput := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/json=%t", run, jsonOutput), func(t *testing.T) {
				checkValidationRepairTime(t, run, jsonOutput)
			})
		}
	}
}

func checkValidationRepairTime(t *testing.T, run int, jsonOutput bool) {
	t.Helper()
	app, out, diagnostic := fixture(t, fake.Bindings())
	app.directory = t.TempDir()
	body := fmt.Sprintf(`apiVersion: argoproj.io/v1alpha1
kind: Workflow
spec:
  entrypoint: main
  activeDeadlineSeconds: %d
  templates:
  - name: main
    dag:
      tasks:
      - {name: first, template: test}
      - {name: second, template: test, depends: first.Succeeded}
  - name: test
    activeDeadlineSeconds: 2700
    container: {image: example.test/check:1, command: [sh, -c], args: ['exit 1']}
`, run)
	if err := os.WriteFile(filepath.Join(app.directory, "workflow.yaml"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"validate", "workflow.yaml"}
	if jsonOutput {
		args = append(args, "-o", "json")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	if jsonOutput {
		assertRepairTimeJSON(t, out.Bytes(), boolInt(run < 4800))
		return
	}
	if strings.Count(out.String(), "Run deadline limits repair time") != boolInt(run < 4800) {
		t.Fatal(out.String())
	}
	if run < 4800 && !strings.Contains(strings.ReplaceAll(out.String(), "\n", " "), "Extend the run deadline for step + notice + assist; allow for late starts.") {
		t.Fatal(out.String())
	}
}

func assertRepairTimeJSON(t *testing.T, output []byte, want int) {
	t.Helper()
	var result validationResult
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, f := range result.Findings {
		if f.Code != "repair_time" {
			continue
		}
		count++
		if !f.Advisory || len(f.Reason) > 40 || len(f.Remedy) > 120 || f.Path != "spec.activeDeadlineSeconds" {
			t.Fatal(f)
		}
	}
	if count != want || !result.OK || len(result.Refusals) != 0 {
		t.Fatal(string(output))
	}

}

func TestValidateOwnBuildHasRepairTime(t *testing.T) {
	app, out, diagnostic := fixture(t, fake.Bindings())
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	app.directory = root
	if code := app.run(t.Context(), []string{"validate", ".oberth/build.yaml", "-o", "json"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var result validationResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	for _, f := range result.Findings {
		if f.Code == "repair_time" {
			t.Fatal(f)
		}
	}
}

func TestValidateAssistWindowsMatchShippedChart(t *testing.T) {
	raw, err := os.ReadFile("../../charts/oberth/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Assist struct {
			Notice int64 `json:"notice_ttl_seconds"`
			TTL    int64 `json:"ttl_seconds"`
		} `json:"assist"`
	}
	if err := yaml.Unmarshal(raw, &values); err != nil {
		t.Fatal(err)
	}
	if time.Duration(values.Assist.Notice)*time.Second != admissioncontract.DefaultHoldNoticeTTL || time.Duration(values.Assist.TTL)*time.Second != admissioncontract.DefaultHoldTTL {
		t.Fatal("offline windows differ from shipped server", values)
	}
}
