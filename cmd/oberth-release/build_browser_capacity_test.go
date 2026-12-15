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
	if strings.Join(targets[:min(3, len(targets))], " ") != "compile-go compile-browser browser-ui-0" {
		t.Fatal("browser UI is offered behind the race backlog", targets)
	}
	if dag.Tasks[2].Name != "browser-ui-0" || dag.Tasks[2].Depends != "compile-browser.Succeeded" {
		t.Fatal("browser UI no longer starts directly from its inputs", dag.Tasks[2])
	}
	for _, task := range dag.Tasks[3:] {
		if task.Depends != "compile-browser.Succeeded" {
			t.Fatal("native backlog can fill the node before browser inputs exist", task.Name, task.Depends)
		}
	}
	browser := w.GetTemplateByName("browser").Container.Resources
	native := w.GetTemplateByName("go-shard").Container.Resources
	// Six 950m native leaves with 50m executors plus one 500m browser
	// with its 50m executor reserve 6550m, below the recorded 7100m free.
	cpu := 6*(native.Requests.Cpu().MilliValue()+50) + browser.Requests.Cpu().MilliValue() + 50
	if cpu > 6550 || browser.Requests.Cpu().IsZero() {
		t.Fatalf("browser cannot fit beside six native leaves: %dm", cpu)
	}
	if browser.Limits.Cpu().MilliValue() != 6000 || browser.Requests.Memory().String() != "6Gi" || browser.Limits.Memory().String() != "8Gi" {
		t.Fatal("browser lost its burst CPU or measured memory budget", browser)
	}
}
