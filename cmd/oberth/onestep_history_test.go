package main

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const rvRootWorkflow = `apiVersion: argoproj.io/v1alpha1
kind: Workflow
metadata: {generateName: review-}
spec:
  entrypoint: test
  activeDeadlineSeconds: 3600
  templates:
    - name: test
      inputs:
        artifacts:
          - name: source
            path: /work/src
            mode: 0755
            plugin:
              name: oberth
              key: '{{workflow.parameters.oberth-source}}'
              configuration: '{"version":1,"kind":"main"}'
      container:
        image: oberth.ci/test:1
        workingDir: /work/src
        command: [sh, -eu, -c]
        args: ["sh test.sh"]
`

func rvRootFixture(t *testing.T) (*heldStatusFixture, *productionHelper) {
	t.Helper()
	d := newDeliveryFixture(t)
	config, w := prepareHoldWorkflow(t, d, io.Discard, holdWorkflowFixture{document: rvRootWorkflow})
	configurePatchChannels(t, &config, w, d.o.c.clock.Now)
	n := w.Status.Nodes["node"]
	n.TemplateName, n.DisplayName = "test", "review-display"
	w.Status.Nodes[n.ID] = n
	pods := config.Pods.(*argofake.Pods)
	helper := &productionHelper{Pods: pods, generation: 1, since: d.o.c.clock.Now()}
	pods.ExecFunc, config.Pods = helper.exec, helper
	f := heldStatusFor(t, d.o, config, "abcdef1234567890abcdef1234567890")
	saveReaderStep(t, serverLogs{f.owner}, f.run, stepmodel.RunStep{Path: "", Name: "test", Status: stepmodel.StepRunning, AttemptCount: 1, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: f.run.Origin.NativeUID()}, Attempts: []stepmodel.StepAttempt{{NodeID: n.ID, PodName: pods.Object.Name, Status: stepmodel.StepRunning}}})
	return f, helper
}

func TestRVFinishedOneStepListName(t *testing.T) {
	f, helper := rvRootFixture(t)
	loop := oneStepLoop{status: f, helper: helper, name: "test"}
	raw := loop.reserve(t)
	held := loop.list(t)
	loop.inspect(t)
	loop.resume(t, held)
	loop.finish(t, raw)
	var page apicontract.RunPage
	body := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_list", apicontract.RunListArgs{})
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Runs {
		if r.ID == f.run.ID {
			if len(r.AssistSteps) != 1 || r.AssistSteps[0] != "test" {
				t.Fatalf("finished run_list assist_steps=%q; want [test]", r.AssistSteps)
			}
			return
		}
	}
	t.Fatal("finished run absent")
}
