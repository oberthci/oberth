package argoworkflow

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
)

func TestOwnCIShardsFitProductionAndStayArmed(t *testing.T) {
	raw, err := os.ReadFile("../../.oberth/build.yaml")
	if err != nil {
		t.Fatal(err)
	}
	w, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	assertCIShardParent(t, w)
	want := ciShardNames(t)
	group := w.GetTemplateByName("go-tests")
	if group == nil || group.DAG == nil || len(group.DAG.Tasks) != len(want) {
		t.Fatal("all weighted test shards must be native parallel leaves")
	}
	if group.DAG.FailFast == nil || *group.DAG.FailFast {
		t.Fatal("a failed sibling must not suppress other shards")
	}
	assertCIShardTargets(t, group, want)
	for _, task := range group.DAG.Tasks {
		if !want[task.Name] || task.Depends != ciCompilationDependency(task.Name) {
			t.Fatal("shard missing or compilation dependency changed", task)
		}
		delete(want, task.Name)
		assertCIShardCall(t, w, task)
	}
	assertCIShardsArmed(t, w, raw)
}

func ciCompilationDependency(name string) string {
	switch name {
	case "compile-go":
		return ""
	case "browser-ui-0", "browser-go", "browser-ui-1":
		return "compile-browser.Succeeded"
	case "compile-browser", "gitcache-0", "plans":
		return "compile-go.Succeeded"
	default:
		return "compile-go.Succeeded && (compile-browser.Succeeded || compile-browser.Failed || compile-browser.Errored)"
	}
}

func assertCIShardTargets(t *testing.T, group *wf.Template, want map[string]bool) {
	t.Helper()
	targets := strings.Fields(group.DAG.Target)
	if len(targets) != len(want) || strings.Join(targets[:7], " ") != "compile-go compile-browser browser-ui-0 browser-go browser-ui-1 gitcache-0 plans" {
		t.Fatal("browser UI, gitcache and plans must be offered before the race backlog", targets)
	}
	seen := map[string]bool{}
	for _, name := range targets {
		if !want[name] || seen[name] {
			t.Fatal("target inventory drift", name)
		}
		seen[name] = true
	}
}

func ciShardNames(t *testing.T) map[string]bool {
	t.Helper()
	body, err := os.ReadFile("../../hack/ci-shards.json")
	if err != nil {
		t.Fatal(err)
	}
	weights := map[string]struct {
		Packages   []string
		TestShards int `json:"test_shards"`
	}{}
	if err := json.Unmarshal(body, &weights); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"compile-go": true, "compile-browser": true, "plans": true, "python": true, "browser-go": true, "browser-ui-0": true, "browser-ui-1": true}
	for name, item := range weights {
		for i := range item.TestShards {
			want[name+"-"+strconv.Itoa(i)] = true
		}
	}
	return want
}

func assertCIShardParent(t *testing.T, w *wf.Workflow) {
	t.Helper()
	assertCICriticalReservations(t, w)
	if w.Spec.ActiveDeadlineSeconds == nil || *w.Spec.ActiveDeadlineSeconds != 2*60*60 {
		t.Fatal("cold builds must have a two-hour workflow deadline")
	}
	root := w.GetTemplateByName(w.Spec.Entrypoint)
	if root.DAG.Target != "policy-names-pass lint-and-guards-pass store-check go-tests-pass-with-race cache-save" {
		t.Fatal("build and lint must be offered before the race backlog")
	}
	found := false
	for _, task := range root.DAG.Tasks {
		if task.Name == "go-tests-pass-with-race" {
			found = task.Template == "go-tests" && task.Depends == "prepare-base.Succeeded"
		}
	}
	if !found {
		t.Fatal("the build must execute the complete test DAG after the pinned base")
	}
}

func assertCICriticalReservations(t *testing.T, w *wf.Workflow) {
	t.Helper()
	for _, name := range []string{"go", "store-check", "lint-and-guards-pass"} {
		resources := w.GetTemplateByName(name).Container.Resources
		if resources.Requests.Cpu().String() != "950m" || resources.Requests.Memory().String() != "8Gi" || resources.Limits.Cpu().String() != "6" || resources.Limits.Memory().String() != "8Gi" {
			t.Fatal("critical checks need the same CPU admission floor as race Pods", name, resources)
		}
	}
}

func assertCIShardCall(t *testing.T, w *wf.Workflow, task wf.DAGTask) {
	t.Helper()
	if strings.HasPrefix(task.Name, "compile-") {
		leaf, err := defaults.Template(w.Spec.TemplateDefaults, w.GetTemplateByName(task.Template))
		if err != nil {
			t.Fatal(err)
		}
		assertCIShardBudgets(t, leaf, "950m")
		kind := strings.TrimPrefix(task.Name, "compile-")
		if task.Template != kind+"-prepare" || strings.Join(leaf.Container.Command, " ") != "bash hack/ci-prepare.sh" || strings.Join(leaf.Container.Args, " ") != kind {
			t.Fatal("compilation must fail before consumers can run", task)
		}
		assertCICompiledInputs(t, leaf, kind, false)
		return
	}
	if strings.HasPrefix(task.Name, "browser-") {
		assertCIBrowser(t, w, task)
		return
	}
	if len(task.Arguments.Parameters) != 1 || task.Arguments.Parameters[0].Name != "shard" || task.Arguments.Parameters[0].Value.String() != task.Name {
		t.Fatal("shard argument differs", task)
	}
	leaf, err := defaults.Template(w.Spec.TemplateDefaults, w.GetTemplateByName(task.Template))
	if err != nil {
		t.Fatal(err)
	}
	cpu := "950m"
	if task.Template == "store-shard" {
		cpu = "500m"
	}
	assertCIShardBudgets(t, leaf, cpu)
	assertCIShardSharedMemory(t, leaf)
	assertCIShardEnvironment(t, leaf)
	assertCICompiledInputs(t, leaf, "go", true)
}

func assertCICompiledInputs(t *testing.T, leaf *wf.Template, kind string, readOnly bool) {
	t.Helper()
	env := map[string]string{}
	for _, variable := range leaf.Container.Env {
		env[variable.Name] = variable.Value
	}
	if env["CI_PREPARED"] != "/work/shared/ci/"+kind || env["CI_EXECUTOR"] != kind {
		t.Fatal("compiled inputs lost their executor identity", leaf.Name, env)
	}
	for _, mount := range leaf.Container.VolumeMounts {
		if mount.Name == "work" && mount.MountPath == "/work/shared" && mount.ReadOnly == readOnly {
			return
		}
	}
	t.Fatal("compiled inputs lost their run-local mount or identity", leaf.Name)
}

func assertCIShardBudgets(t *testing.T, leaf *wf.Template, cpu string) {
	t.Helper()
	if leaf.ActiveDeadlineSeconds == nil || leaf.ActiveDeadlineSeconds.IntValue() != 2700 {
		t.Fatal("shard must allow one fix and rerun within the workflow")
	}
	resources := leaf.Container.Resources
	if resources.Requests.Cpu().String() != cpu || resources.Requests.Memory().String() != "6Gi" || resources.Limits.Memory().String() != "8Gi" || resources.Limits.Cpu().String() != "6" {
		t.Fatal("seven-shard burst budget changed", resources)
	}
	if len(leaf.Inputs.Artifacts) != 1 || leaf.Inputs.Artifacts[0].Path != "/work/src" {
		t.Fatal("source must be delivered read-only to each shard")
	}
}

func assertCIShardSharedMemory(t *testing.T, leaf *wf.Template) {
	t.Helper()
	volume, mount := false, false
	for _, v := range leaf.Volumes {
		if v.Name == "test-shm" && v.EmptyDir != nil {
			volume = v.EmptyDir.Medium == "Memory" && v.EmptyDir.SizeLimit != nil && v.EmptyDir.SizeLimit.String() == "1Gi"
		}
	}
	for _, v := range leaf.Container.VolumeMounts {
		if v.Name == "test-shm" && v.MountPath == "/dev/shm" && !v.ReadOnly {
			mount = true
		}
	}
	if !volume || !mount {
		t.Fatal("race Pods need bounded memory-backed shared memory")
	}
}

func assertCIShardEnvironment(t *testing.T, leaf *wf.Template) {
	t.Helper()
	env := map[string]string{}
	for _, v := range leaf.Container.Env {
		env[v.Name] = v.Value
	}
	if env["CI_SHARD"] != "{{inputs.parameters.shard}}" || !slices.Equal(leaf.Container.Command, []string{"bash", "hack/ci-go.sh", "shard"}) || len(leaf.Container.Args) != 0 {
		t.Fatal("shard does not run its selected suite")
	}
	if env["GOMAXPROCS"] != "4" || env["CHECK_P"] != "1" || env["CHECK_PARALLEL"] != "8" || env["GOMEMLIMIT"] != "2GiB" {
		t.Fatal("unbounded race concurrency", env)
	}
}

func assertCIShardsArmed(t *testing.T, w *wf.Workflow, raw []byte) {
	t.Helper()
	r := documentationDocument(requestFor(t, w), raw)
	r.Defaults = installationPriorityDefaults(t, "oberth")
	r.Grants = ownPolicyGrants(r)
	hooks := identityHooks()
	hooks.LoginAudience = ownChartAudience(t)
	prepared, err := prepareDocumentation(t, r, Policy{ServerNamespace: "oberth", ArgoNamespace: "ci", PVCClaims: map[string]bool{"build-cache": true}}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	// Patch-only holds add the seed writers and secret step; shards stay ordinary.
	want := map[string]string{
		"cache-warm":           "shared storage",
		"cache-save":           "shared storage",
		"policy-names-pass":    "reads a secret",
		"lint-and-guards-pass": "",
		"prepare-base":         "",
		"store-check":          "",
		"release-bytes-build":  "",
	}
	shards := ciShardNames(t)
	for name := range shards {
		want[name] = ""
	}
	for _, entry := range prepared.View().Plan.Entries {
		mode, ok := want[entry.Name]
		if !ok {
			t.Fatal("unexpected or duplicate CI leaf", entry.Name)
		}
		if !entry.HoldEligible || entry.HoldRefusal != "" || string(entry.HoldPatchOnly) != mode {
			t.Fatal("CI leaf lost its hold mode", entry.Name, entry.HoldEligible, entry.HoldRefusal, entry.HoldPatchOnly)
		}
		if entry.SecretRoute != (mode == "reads a secret") || (shards[entry.Name] && !slices.Contains([]string{"go-shard", "store-shard", "browser", "go-prepare", "browser-prepare"}, entry.Template)) {
			t.Fatal("CI leaf changed secret route or shard template", entry.Name)
		}
		delete(want, entry.Name)
	}
	if len(want) != 0 {
		t.Fatal("CI leaves missing holds", want)
	}
}

func assertCIBrowser(t *testing.T, w *wf.Workflow, task wf.DAGTask) {
	t.Helper()
	leaf, err := defaults.Template(w.Spec.TemplateDefaults, w.GetTemplateByName(task.Template))
	if err != nil {
		t.Fatal(err)
	}
	assertCIShardBudgets(t, leaf, "500m")
	assertCIShardSharedMemory(t, leaf)
	assertCICompiledInputs(t, leaf, "browser", true)
	cache, part := ciBrowserEnvironment(leaf)
	if cache != "/cache/browser-build" {
		t.Fatal("browser compiler cache must belong to its pinned executor", cache)
	}
	if task.Template != "browser" || len(task.Arguments.Parameters) != 1 || task.Arguments.Parameters[0].Name != "part" || task.Arguments.Parameters[0].Value.String() != strings.TrimPrefix(task.Name, "browser-") || part != "{{inputs.parameters.part}}" || len(leaf.Container.Args) != 0 || leaf.Container.Image != "docker.io/cimg/go@sha256:9c783ce5656c30bbc054eed3bdab405d5103b07ca74acd2a56a2d1f8d6e8bea3" || strings.Join(leaf.Container.Command, " ") != "bash hack/browser-ci.sh" {
		t.Fatal("browser tests require the pinned tool executor", task)
	}
}

func ciBrowserEnvironment(leaf *wf.Template) (cache, part string) {
	for _, value := range leaf.Container.Env {
		switch value.Name {
		case "GOCACHE":
			cache = value.Value
		case "BROWSER_PART":
			part = value.Value
		}
	}
	return cache, part
}
