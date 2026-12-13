package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"helm.sh/helm/v3/pkg/chart/loader"
)

func TestReleaseRegistryWrittenStepKeepsKeyPrivate(t *testing.T) {
	w, err := argoworkflow.Decode(ownWorkflow(t, "release"))
	if err != nil {
		t.Fatal(err)
	}
	binary := releaseHelpBinary(t)
	for _, which := range []string{"success", "refused", "push-refused", "missing", "invalid", "disk"} {
		t.Run(which, func(t *testing.T) { checkRegistryStep(t, w, binary, which) })
	}
}

func checkRegistryStep(t *testing.T, w *wf.Workflow, binary, which string) {
	t.Helper()
	var writes atomic.Int32
	server := registryKeyServer(t, which, &writes)
	values := registryStepValues(t, binary, which)
	values["RELEASE_REGISTRY_HOST"] = strings.TrimPrefix(server.URL, "http://")

	output, err := executeWorkflowTemplate(t, w, w.GetTemplateByName("release-images-pushed"), values)
	if (err == nil) != (which == "success") || strings.Contains(string(output), "fixture-private-material") {
		t.Fatal("registry step accepted failure or exposed credentials", err, string(output))
	}
	if which == "success" {
		assertRegistryChartTargets(t, values["RELEASE_REGISTRY_HOST"])
		again, err := executeWorkflowTemplate(t, w, w.GetTemplateByName("release-images-pushed"), values)
		if err != nil || len(again) != 0 {
			t.Fatal("identical step retry refused", err, string(again))
		}
	}
	if _, err := os.Stat(values["DOCKER_CONFIG"]); !os.IsNotExist(err) {
		t.Fatal("private login survived step", err)
	}
	want := int32(0)
	if which == "success" {
		want = 2
	}
	if writes.Load() != want {
		t.Fatal("wrong image publication count", writes.Load())
	}
}

func registryStepValues(t *testing.T, binary, which string) map[string]string {
	t.Helper()

	dir := workflowFixture(t)
	if err := os.Symlink(binary, filepath.Join(dir, "shared/oberth-release")); err != nil {
		t.Fatal(err)
	}
	writeFixtureCommand(t, filepath.Join(dir, "shared/oberth"), `[ "$1 $2 $3" = 'secretstore exec --' ] || exit 96
shift 3
exec "$@"`)
	writeFixtureCommand(t, filepath.Join(dir, "bin/stat"), `printf '%s\n' "${PRIVATE_FS:-tmpfs}"`)
	values := workflowValues(dir)

	values["DOCKER_CONFIG"] = filepath.Join(dir, "registry")
	values["OBERTH_SECRETS_DIR"] = filepath.Join(dir, "secrets")
	if which == "disk" {
		values["PRIVATE_FS"] = "ext4"
	}
	file := filepath.Join(values["OBERTH_SECRETS_DIR"], "oberth/data/release/registry-key")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	key := registryFixtureKey
	if which == "invalid" {
		key = "{fixture-private-material"
	}
	if which != "missing" {
		writePrivateFixture(t, file, key)
	}
	for _, image := range []string{"oberth", "oberth-source-plugin"} {
		registryFixtureIndex(t, filepath.Join(dir, "shared/dist"), image)
	}

	return values
}

func assertRegistryChartTargets(t *testing.T, host string) {
	t.Helper()
	chart, err := loader.LoadDir("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"imageRepository", "sourcePluginImageRepository"} {
		repository, _ := chart.Values[field].(string)
		_, path, ok := strings.Cut(repository, "/")
		if !ok {
			t.Fatal("chart image repository is invalid")
		}
		ref, err := name.NewTag(host + "/" + path + ":v1.2.3")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := remote.Head(ref, remote.WithAuth(&authn.Basic{Username: "_json_key", Password: registryFixtureKey})); err != nil {
			t.Fatal("push differs from the signed chart repository", err)
		}
	}
}
