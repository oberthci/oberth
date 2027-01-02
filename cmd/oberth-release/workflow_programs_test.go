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
		templates := w.Spec.Templates
		if w.Spec.TemplateDefaults != nil {
			templates = append(templates, *w.Spec.TemplateDefaults)
		}
		for _, step := range templates {
			if pipelineTemplateHasProgram(step) {
				t.Errorf("%s step %s has an inline program", name, step.Name)
			}
		}
	}
}

func pipelineTemplateHasProgram(step wfv1.Template) bool {
	if step.Script != nil {
		return true
	}
	if step.Container == nil {
		return false
	}
	for _, arg := range slices.Concat(step.Container.Command, step.Container.Args) {
		if strings.ContainsAny(arg, "\n;") {
			return true
		}
	}
	return false
}

func TestPipelineProgramGuard(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"script invocation", "container: {command: [bash, hack/ci-release.sh], args: [build]}", false},
		{"direct command", "container: {command: [git], args: [status, --porcelain]}", false},
		{"dag", "dag: {tasks: []}", false},
		{"multiline args", `container: {command: [sh, -c], args: ["a\nb\nc"]}`, true},
		{"multiline command", `container: {command: [sh, -c, "a\nb\nc"]}`, true},
		{"one line args", "container: {command: [sh, -c], args: ['a; b; c']}", true},
		{"one line command", "container: {command: [sh, -c, 'a; b; c']}", true},
		{"script template", "script: {image: python:3, command: [python], source: 'print(1)'}", true},
		{"multiline script", `script: {image: alpine, command: [sh], source: "a\nb\nc"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, err := argoworkflow.Decode([]byte("apiVersion: argoproj.io/v1alpha1\nkind: Workflow\nspec:\n  templates:\n  - name: test\n    " + tc.body + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			if got := pipelineTemplateHasProgram(w.Spec.Templates[0]); got != tc.want {
				t.Fatalf("got %t, want %t", got, tc.want)
			}
		})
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
