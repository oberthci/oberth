package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestPipelineStepsUseScripts(t *testing.T) {
	for _, name := range []string{"build", "release", "walk"} {
		w, err := argoworkflow.Decode(ownWorkflow(t, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range w.Spec.Templates {
			c := step.Container
			if c == nil {
				continue
			}
			for _, arg := range c.Args {
				if strings.ContainsRune(arg, '\n') {
					t.Errorf("%s step %s has a multiline program", name, step.Name)
				}
			}
		}
	}
}

func releaseBuildProgram(t *testing.T, step *wfv1.Template) string {
	t.Helper()
	const script = "hack/ci-release.sh"
	c := step.Container
	if !slices.Equal(c.Command, []string{"bash", script}) || len(c.Args) != 0 {
		t.Fatal("unexpected release command", c.Command, c.Args)
	}
	body, err := os.ReadFile("../../" + script)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
