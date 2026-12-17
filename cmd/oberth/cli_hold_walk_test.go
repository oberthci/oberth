package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Native execution is simulated; receipt, CLI parsers, service, store, logs,
// patch export and resume are the production composition.
func TestCLIHoldPrintedPathWalk(t *testing.T) {
	f, helper := productionHoldChain(t, false, "inline")
	h := f.listAndWait(t, 1)
	saveReaderStep(t, serverLogs{f.status.owner}, f.status.run, stepmodel.RunStep{Path: h.Step, Name: "unit", Status: stepmodel.StepRunning, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: f.status.run.Origin.NativeUID()}, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}})
	f.status.owner.native = f.status.observed
	receipt := strings.Join((app.PushResult{Outcomes: []app.Outcome{{RunID: f.status.run.ID, Ref: "refs/heads/topic", State: "started"}}}).Lines(), "\n")
	t.Logf("push receipt:\n%s", receipt)
	line := cliHoldNext(t, receipt, "run wait")
	for _, next := range []string{"log", "run hold exec", "run patch", "run hold list", "run resume", "run wait"} {
		words, ok := shellWords(line)
		if !ok {
			t.Fatal("uncopyable command", line)
		}
		out := string(f.run(t, 0, words[1:]...))
		t.Logf("$ %s\n%s", line, out)
		line = cliHoldNext(t, out, next)
	}
	if helper.execs != 1 || helper.reruns != 1 || helper.Deletes != 0 {
		t.Fatal("walk dispatched unexpected work", helper)
	}
	cliHoldAwaitVerdict(t, f, line)
}
