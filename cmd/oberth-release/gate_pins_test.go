package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestWorkflowGatesRefuseUnpinnedGoBeforeWork(t *testing.T) {
	wf, err := argoworkflow.Decode(ownWorkflow(t, "build"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go", "go-shard", "store-check"} {
		t.Run(name, func(t *testing.T) {
			dir := workflowFixture(t)
			writeFixtureCommand(t, filepath.Join(dir, "bin/go"), `if [ "$*" = 'env GOVERSION' ]; then echo go1.27.3; exit; fi
echo unexpected > "$FIXTURE_ROOT/unexpected-work"
exit 99
`)
			output, err := executeWorkflowTemplate(t, wf, wf.GetTemplateByName(name), map[string]string{
				"FIXTURE_ROOT": dir, "TARGET": "test", "GOTOOLCHAIN": "go1.27.3+auto",
			})
			if err == nil || string(output) != "use go 1.26.10\n" {
				t.Fatalf("unpinned gate: %v %s", err, output)
			}
			if _, err := os.Stat(filepath.Join(dir, "unexpected-work")); !os.IsNotExist(err) {
				t.Fatal("gate ran work with an unpinned Go", err)
			}
		})
	}
}

func TestWorkflowAuxiliaryStepsRefuseUnpinnedGoBeforeWork(t *testing.T) {
	for _, entry := range [][2]string{{"build", "prepare-base"}, {"release", "prepare-base"}, {"release", "release-bytes-build"}, {"release", "release-images-pushed"}} {
		t.Run(entry[0]+"/"+entry[1], func(t *testing.T) {
			wf, err := argoworkflow.Decode(ownWorkflow(t, entry[0]))
			if err != nil {
				t.Fatal(err)
			}
			dir := workflowFixture(t)
			copyFile(t, "../../hack/prepare-base.sh", filepath.Join(dir, "hack/prepare-base.sh"))
			writeFixtureCommand(t, filepath.Join(dir, "bin/go"), `if [ "$*" = 'env GOVERSION' ]; then echo go1.27.3; exit; fi
echo unexpected > "$FIXTURE_ROOT/unexpected-work"
exit 99
`)
			values := workflowValues(dir)
			values["RELEASE_BUILD_STATUS"] = "passed"
			values["RELEASE_TESTED_COMMIT"] = strings.Repeat("0", 40)
			output, err := executeWorkflowTemplate(t, wf, wf.GetTemplateByName(entry[1]), values)
			if err == nil || string(output) != "use go 1.26.10\n" {
				t.Fatalf("unpinned auxiliary step: %v %s", err, output)
			}
			if _, err := os.Stat(filepath.Join(dir, "unexpected-work")); !os.IsNotExist(err) {
				t.Fatal("step ran work with an unpinned Go", err)
			}
		})
	}
}
