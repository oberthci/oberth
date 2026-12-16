package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestBuildBrowserOfferedBeforeRaceBacklog(t *testing.T) {
	w, err := argoworkflow.Decode(ownWorkflow(t, "build"))
	if err != nil {
		t.Fatal(err)
	}
	dag := w.GetTemplateByName("go-tests").DAG
	targets := strings.Fields(dag.Target)
	if strings.Join(targets[:min(7, len(targets))], " ") != "compile-go compile-browser browser-ui-0 browser-go browser-ui-1 gitcache-0 plans" {
		t.Fatal("browser UI is offered behind the race backlog", targets)
	}
	early := map[string]string{
		"compile-go":      "",
		"compile-browser": "compile-go.Succeeded",
		"gitcache-0":      "compile-go.Succeeded",
		"plans":           "compile-go.Succeeded",
		"browser-ui-0":    "compile-browser.Succeeded",
		"browser-go":      "compile-browser.Succeeded",
		"browser-ui-1":    "compile-browser.Succeeded",
	}
	for _, task := range dag.Tasks {
		want, known := early[task.Name]
		if !known {
			want = "compile-go.Succeeded && (compile-browser.Succeeded || compile-browser.Failed || compile-browser.Errored)"
		}
		if task.Depends != want {
			t.Fatal("test compiler or admission predecessor changed", task.Name, task.Depends)
		}
	}
	browser := w.GetTemplateByName("browser").Container.Resources
	native := w.GetTemplateByName("go-shard").Container.Resources
	// Before the bulk is offered, the two early shards and three surrounding
	// checks reserve at most five native slots. All three browser leaves fit
	// beside them, including each Pod's 50m executor, in the recorded 7100m.
	cpu := 5*(native.Requests.Cpu().MilliValue()+50) + 3*(browser.Requests.Cpu().MilliValue()+50)
	if cpu > 7100 || browser.Requests.Cpu().IsZero() {
		t.Fatalf("browser leaves cannot fit beside the early checks: %dm", cpu)
	}
	if browser.Limits.Cpu().MilliValue() != 6000 || browser.Requests.Memory().String() != "6Gi" || browser.Limits.Memory().String() != "8Gi" {
		t.Fatal("browser lost its burst CPU or measured memory budget", browser)
	}
}
