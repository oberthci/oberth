package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestUIResumeCompilesCurrentSource(t *testing.T) {
	w, err := argoworkflow.Decode(ownWorkflow(t, "build"))
	if err != nil {
		t.Fatal(err)
	}
	step := w.GetTemplateByName("ui").DeepCopy()
	dir := workflowFixture(t)
	uiCompileFixture(t, dir)
	for i, arg := range step.Container.Args {
		step.Container.Args[i] = strings.ReplaceAll(arg, "/ms-playwright", filepath.Join(dir, "browser"))
	}
	values := workflowValues(dir)
	values["PATH"] = filepath.Join(dir, "bin") + ":" + os.Getenv("PATH")
	for _, source := range []string{"first source", "repaired source"} {
		if err := os.WriteFile(filepath.Join(dir, "ui-source"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		if output, err := executeWorkflowTemplate(t, w, step, values); err != nil {
			t.Fatal("browser did not test the current source", err, string(output))
		}
	}
}

func uiCompileFixture(t *testing.T, dir string) {
	t.Helper()
	for _, path := range []string{"browser/chrome-linux", "shared/ui", "tmp/oberth"} {
		if err := os.MkdirAll(filepath.Join(dir, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeFixtureCommand(t, filepath.Join(dir, "browser/chrome-linux/chrome"), "exit 0\n")
	writeFixtureCommand(t, filepath.Join(dir, "shared/ui/api.test"), "exit 0\n")
	if err := os.WriteFile(filepath.Join(dir, "shared/ui/api.test.source"), []byte("first source"), 0600); err != nil {
		t.Fatal(err)
	}
	writeFixtureCommand(t, filepath.Join(dir, "bin/timeout"), "case \"$1\" in --signal=*) shift;; esac\nshift\nexec \"$@\"\n")
	writeFixtureCommand(t, filepath.Join(dir, "bin/go"), `
[ "$CGO_ENABLED" = 0 ] || exit 71
[ "$1" = test ] && [ "$2" = -c ] || exit 72
while [ "$1" != -o ]; do shift; done
cp "$FIXTURE_ROOT/ui-source" "$2.source"
`)
	writeFixtureCommand(t, filepath.Join(dir, "bin/node"), `
case "$1" in -e) exit 0;; esac
cmp "$FIXTURE_ROOT/ui-source" "$OBERTH_UI_BINARY.source"
`)
}

func TestUIUsesThePinnedGoToolchain(t *testing.T) {
	w, err := argoworkflow.Decode(ownWorkflow(t, "build"))
	if err != nil {
		t.Fatal(err)
	}
	step := w.GetTemplateByName("ui")
	if len(step.InitContainers) != 1 {
		t.Fatal("UI repairs need a Go compiler in the held Pod")
	}
	if step.InitContainers[0].Image != w.Spec.TemplateDefaults.Container.Image {
		t.Fatal("UI compiler differs from the pinned build toolchain")
	}
}
