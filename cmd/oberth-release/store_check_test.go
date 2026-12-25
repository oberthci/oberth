package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"helm.sh/helm/v3/pkg/chart/loader"
)

func TestBuildRunsPinnedStoreCheck(t *testing.T) {
	wf, err := argoworkflow.Decode(ownWorkflow(t, "build"))
	if err != nil {
		t.Fatal(err)
	}
	step := storeCheckTemplate(t, wf)
	assertStoreCheckInputs(t, wf, step)
	for _, state := range []string{"pass", "fail", "skip", "missing-binary"} {
		t.Run(state, func(t *testing.T) { executeStoreCheck(t, wf, step, state) })
	}
}

func storeCheckTemplate(t *testing.T, wf *wfv1.Workflow) *wfv1.Template {
	t.Helper()
	found := false
	for _, task := range wf.GetTemplateByName("build").DAG.Tasks {
		if task.Name == "store-check" {
			found = task.Template == "store-check" && task.Depends == "prepare-base.Succeeded" && task.When == ""
		}
	}
	step := wf.GetTemplateByName("store-check")
	if !found || step == nil || len(step.InitContainers) != 1 {
		t.Fatal("build must run the real-store check after base preparation")
	}
	return step
}

func assertStoreCheckInputs(t *testing.T, wf *wfv1.Workflow, step *wfv1.Template) {
	t.Helper()
	chart, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	image := chart.Values["storeNative"].(map[string]any)["server"].(map[string]any)["image"].(map[string]any)
	want := image["registry"].(string) + "/" + image["repository"].(string) + ":" + image["tag"].(string)
	init := step.InitContainers[0]
	if init.Image != want || !regexp.MustCompile(`@sha256:[0-9a-f]{64}$`).MatchString(init.Image) {
		t.Fatal("store binary must use the installed store's reviewed digest", init.Image)
	}
	if step.ActiveDeadlineSeconds == nil || step.ActiveDeadlineSeconds.IntValue() != 1200 || wf.Spec.ActiveDeadlineSeconds == nil || *wf.Spec.ActiveDeadlineSeconds != 2*60*60 {
		t.Fatal("store check lost its step or workflow deadline")
	}
	goStep := wf.GetTemplateByName("go")
	if !step.Container.Resources.Requests.Memory().Equal(*goStep.Container.Resources.Requests.Memory()) || !step.Container.Resources.Limits.Memory().Equal(*goStep.Container.Resources.Limits.Memory()) {
		t.Fatal("store check must use the existing Go memory budget")
	}
}

func prepareStoreCheck(t *testing.T, wf *wfv1.Workflow, step *wfv1.Template, state string) (string, map[string]string, bool) {
	t.Helper()
	dir := workflowFixture(t)
	configureBaseFixture(t, dir)
	values := workflowValues(dir)
	if output, err := executeWorkflowTemplate(t, wf, wf.GetTemplateByName("prepare-base"), values); err != nil {
		t.Fatal("base preparation failed", err, string(output))
	}
	source := filepath.Join(dir, "image/usr/bin/bao")
	if state != "missing-binary" {
		if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
			t.Fatal(err)
		}
		writeFixtureCommand(t, source, "exit 0\n")
	}
	init := step.InitContainers[0].Container.DeepCopy()
	for i, arg := range init.Args {
		init.Args[i] = strings.NewReplacer("/work/shared", dir+"/shared", "/usr/bin/bao", source).Replace(arg)
	}
	output, err := executeWorkflowTemplate(t, wf, &wfv1.Template{Container: init}, values)
	if state == "missing-binary" {
		if err == nil {
			t.Fatal("missing pinned binary passed initialization", string(output))
		}
		return dir, values, false
	}
	if err != nil {
		t.Fatal("store binary preparation failed", err, string(output))
	}
	return dir, values, true
}

func executeStoreCheck(t *testing.T, wf *wfv1.Workflow, step *wfv1.Template, state string) {
	t.Helper()
	dir, values, prepared := prepareStoreCheck(t, wf, step, state)
	if !prepared {
		return
	}
	goPath := filepath.Join(dir, "bin/go")
	body, err := os.ReadFile(goPath)
	if err != nil {
		t.Fatal(err)
	}
	probe := `if [ "$1" = test ]; then
  printf '%s\n' "$*" "$GOFLAGS" "$OBERTH_TEST_GIT" "$(command -v bao)" > "$FIXTURE_ROOT/store-test"
  case "$STORE_TEST_STATE" in
    pass) printf '%s\n' '--- PASS: TestComposedStoreRefusesConditionedPathFromBranchPod (0.01s)'; exit;;
    fail) exit 7;;
    skip) printf '%s\n' '--- SKIP: TestComposedStoreRefusesConditionedPathFromBranchPod (0.01s)'; exit;;
  esac
fi
`
	body = []byte(strings.Replace(string(body), "#!/bin/sh\n", "#!/bin/sh\n"+probe, 1))
	if err := testwait.WriteExecutable(goPath, body, 0700); err != nil {
		t.Fatal(err)
	}
	values["STORE_TEST_STATE"] = state
	output, err := executeWorkflowTemplate(t, wf, step, values)
	if (err == nil) != (state == "pass") {
		t.Fatal("store check concealed failure or missing pass", state, err, string(output))
	}
	invocation, err := os.ReadFile(filepath.Join(dir, "store-test"))
	if err != nil {
		t.Fatal("real-store test was not invoked", err, string(output))
	}
	for _, want := range []string{"-race -count=1 -timeout=10m ./cmd/oberth -run ^TestComposedStoreRefusesConditionedPathFromBranchPod$", "-tags=store_integration", dir + "/shared/store-git.", dir + "/shared/store-tools/bao"} {
		if !strings.Contains(string(invocation), want) {
			t.Fatal("store check lost its pinned tools or real-store test", want, string(invocation))
		}
	}
	// A resumed step keeps its directories; a second run must still build its Git.
	if output, err := executeWorkflowTemplate(t, wf, step, values); (err == nil) != (state == "pass") {
		t.Fatal("repeated store check failed on its own leftovers", state, err, string(output))
	}
}
