package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const walkEdit = `printf 'ready\n' > ready.txt.tmp && mv ready.txt.tmp ready.txt`

// The Workflow and Pod are simulated. The edit runs in a local workspace and
// resume checks its contents. The CLI, service, store and patch export are real.
func TestCLIHoldPrintedPathWalk(t *testing.T) {
	f, helper := productionHoldChain(t, false, "inline")
	workspace := t.TempDir()
	if err := checkWalkSource(workspace); !os.IsNotExist(err) {
		t.Fatal("expected the original check to fail for missing ready.txt", err)
	}
	helper.ExecFunc = walkSourceExec(helper, workspace)
	h := prepareRepairLog(t, f)
	receipt := strings.Join((app.PushResult{Outcomes: []app.Outcome{{RunID: f.status.run.ID, Ref: "refs/heads/topic", State: "started"}}}).Lines(), "\n")
	t.Logf("push receipt:\n%s", receipt)
	line := cliHoldNext(t, receipt, "run wait")
	for _, next := range []string{"log", "run hold exec", "run patch", "run hold list", "run resume", "run wait"} {
		out := runWalkCommand(t, f, line)
		if next == "run patch" {
			// Use the positional run and step in the printed inspection command.
			// Supply only the repair argv, following hold exec help.
			inspect := strings.TrimSuffix(line, commandWord(`["pwd"]`))
			if inspect == line {
				t.Fatal("missing inspection argv", line)
			}
			argv, err := json.Marshal([]string{"sh", "-c", walkEdit})
			if err != nil {
				t.Fatal(err)
			}
			out = runWalkCommand(t, f, inspect+commandWord(string(argv)))
		}
		if next == "run hold list" && !strings.Contains(out, "+ready\n") {
			t.Fatal("patch is missing the workspace edit", out)
		}
		line = cliHoldNext(t, out, next)
	}
	if helper.execs != 2 || helper.reruns != 1 || helper.Deletes != 0 {
		t.Fatal("walk dispatched unexpected work", helper)
	}
	cliHoldAwaitVerdict(t, f, h, line)
}

func prepareRepairLog(t *testing.T, f *productionChain) model.LiveHold {
	t.Helper()
	h := f.listAndWait(t, 1)
	saveReaderStep(t, serverLogs{f.status.owner}, f.status.run, stepmodel.RunStep{Path: h.Step, Name: "unit", Status: stepmodel.StepRunning, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: f.status.run.Origin.NativeUID()}, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}})
	f.status.owner.native = f.status.published()
	return h
}

func runWalkCommand(t *testing.T, f *productionChain, line string) string {
	t.Helper()
	words, ok := shellWords(line)
	if !ok {
		t.Fatal("uncopyable command", line)
	}
	out := string(f.run(t, 0, words[1:]...))
	t.Logf("$ %s\n%s", line, out)
	return out
}

func checkWalkSource(workspace string) error {
	data, err := os.ReadFile(filepath.Join(workspace, "ready.txt"))
	if err == nil && string(data) != "ready\n" {
		return fmt.Errorf("ready.txt has unexpected contents")
	}
	return err
}

func walkSourceExec(helper *productionHelper, workspace string) func(context.Context, argojob.ExecRequest) error {
	return func(ctx context.Context, q argojob.ExecRequest) error {
		switch q.Command[1] {
		case "exec":
			argv := q.Command[slices.Index(q.Command, "--")+1:]
			if slices.Equal(argv, []string{"sh", "-c", walkEdit}) {
				cmd := exec.CommandContext(ctx, "sh", "-c", walkEdit)
				cmd.Dir = workspace
				if err := cmd.Run(); err != nil {
					return err
				}
			} else if !slices.Equal(argv, []string{"pwd"}) {
				return fmt.Errorf("unexpected inspection argv: %q", argv)
			} else if _, err := fmt.Fprintln(q.Out, "/work/src"); err != nil {
				return err
			}
		case "preview", "capture":
			data, err := os.ReadFile(filepath.Join(workspace, "ready.txt"))
			if err != nil {
				return err
			}
			capture := assistpatch.Capture{Changes: map[string]assistpatch.Change{"ready.txt": {File: assistpatch.File{Data: data}}}}
			if err := json.NewEncoder(q.Out).Encode(capture); err != nil {
				return err
			}
			q.Out = io.Discard
		case "rerun":
			if err := checkWalkSource(workspace); err != nil {
				return err
			}
		}
		return helper.exec(ctx, q)
	}
}
