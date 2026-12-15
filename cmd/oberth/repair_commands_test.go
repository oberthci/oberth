package main

import (
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRepairPrintedResumeCommandsUseLiveHold(t *testing.T) {
	for _, command := range [][]string{{"run", "hold", "list"}, {"run", "wait"}} {
		t.Run(strings.Join(command, "-"), func(t *testing.T) {
			f, helper := productionHoldChain(t, false, "inline")
			helper.generation = 7
			h := f.listAndWait(t, 7)
			words := append(append([]string{}, command...), f.status.run.ID)
			if command[1] == "wait" {
				words = append(words, "--until", "held")
			}
			out := string(f.run(t, 0, words...))
			line := repairResumeLine(t, out)
			fields, err := readPrinted(t, line)
			if err != nil || fields["id"] != f.status.run.ID || fields["step"] != h.Step || fields["pod_uid"] != h.PodUID || fields["hold_generation"] != "7" {
				t.Fatal("printed resume lost the current hold", fields, err, out)
			}
			parsed, ok := shellWords(line)
			if !ok {
				t.Fatal("resume is not shell-copyable", line)
			}
			f.run(t, 0, parsed[1:]...)
			if helper.reruns != 1 || helper.Deletes != 0 {
				t.Fatal("printed resume did not rerun the held Pod", helper)
			}
		})
	}
}

func repairResumeLine(t *testing.T, out string) string {
	t.Helper()
	var found []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "next: oberth run resume ") {
			found = append(found, strings.TrimPrefix(line, "next: "))
		}
	}
	if len(found) != 1 {
		t.Fatal("expected one resume command for the usable hold", out)
	}
	return found[0]
}

func TestRepairUnusableHoldKeepsReasonWithoutResume(t *testing.T) {
	f := newHeldStatusFixture(t)
	w := f.config.Workflows.(*patchWorkflows).Object
	w.Status.Nodes["gone"] = wf.NodeStatus{ID: "gone", Name: w.Name + ".gone", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded}
	f.observe(t)
	out, diagnostic, code := runAgreementCLI(t, f, []string{"run", "hold", "list", f.run.ID})
	if code != 0 || !strings.Contains(out, "run is still finishing") || strings.Contains(out, "next: oberth run resume ") {
		t.Fatal("unusable hold gained a resume or lost its reason", code, out, diagnostic)
	}
}

func TestRepairHoldJSONMatchesMCP(t *testing.T) {
	f := newHeldStatusFixture(t)
	f.observe(t)
	raw := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	out, diagnostic, code := runAgreementCLI(t, f, []string{"run", "hold", "list", f.run.ID, "--json"})
	var mcp, cli map[string]any
	if err := json.Unmarshal(raw, &mcp); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &cli); err != nil || code != 0 || !reflect.DeepEqual(cli, mcp) {
		t.Fatal("CLI JSON changed MCP fields", code, out, diagnostic, err)
	}
}

func TestRepairListOneResumePerUsableHold(t *testing.T) {
	holds := []model.LiveHold{
		{HeldNotice: model.HeldNotice{RunID: "deadbeef", Step: "build's [0]", PodUID: "pod-one", Generation: 3}, Actionable: true},
		{HeldNotice: model.HeldNotice{RunID: "deadbeef", Step: "test", PodUID: "pod-two", Generation: 4}, Actionable: true},
		{HeldNotice: model.HeldNotice{RunID: "deadbeef", Step: "blocked", PodUID: "pod-three", Generation: 5}, Reason: "hold release pending"},
		{HeldNotice: model.HeldNotice{RunID: "deadbeef", Step: "unknown"}, AvailabilityUnknown: true, Reason: "hold status unavailable"},
	}
	b := fake.Bindings()
	b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: holds}}
	a, out, diagnostic := fixture(t, b)
	if code := a.run(t.Context(), []string{"run", "hold", "list", "deadbeef"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var lines []string
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "next: ") {
			lines = append(lines, strings.TrimPrefix(line, "next: "))
		}
	}
	if len(lines) != 2 || !strings.Contains(out.String(), holds[2].Reason) || !strings.Contains(out.String(), holds[3].Reason) {
		t.Fatal("hold hints or reasons changed", out.String())
	}
	for i, line := range lines {
		fields, err := readPrinted(t, line)
		if err != nil || fields["step"] != holds[i].Step || fields["pod_uid"] != holds[i].PodUID || fields["hold_generation"] != strconv.FormatInt(holds[i].Generation, 10) {
			t.Fatal("hold identities were not shell-quoted", fields, err, line)
		}
	}
}

func TestRepairWaitResumeOnlyForCurrentHeldResult(t *testing.T) {
	row, _, _ := findCommand(commands(), []string{"run", "wait"})
	for _, scenario := range []string{"held", "any", "finished", "timed-out", "terminal", "json", "no-notices"} {
		t.Run(scenario, func(t *testing.T) {
			a, out, _ := fixture(t, fake.Bindings())
			result := apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}, HeldNotices: []model.HeldNotice{{Step: "build", PodUID: "pod", NodeID: "node", Generation: 1}}}
			options := commonOptions{input: []byte(`{"until":"held"}`)}
			switch scenario {
			case "any", "finished":
				options.input = []byte(`{"until":"` + scenario + `"}`)
			case "timed-out":
				result.TimedOut = true
			case "terminal":
				result.Run.Status = stepmodel.RunPassed
			case "json":
				options.json = true
			case "no-notices":
				result.HeldNotices = nil
			}
			data, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			a.remoteResultExit(row, data, options, []model.LiveHold{{HeldNotice: model.HeldNotice{RunID: "deadbeef", Step: "build", PodUID: "pod", NodeID: "node", Generation: 1}, PodName: "held-pod", Actionable: true}})
			if got := strings.Count(out.String(), "next: oberth run resume "); got != boolCount(scenario == "held") {
				t.Fatal("wait suggested an unusable hold", out.String())
			}
			wantNextHold := scenario != "json" && scenario != "no-notices"
			if strings.Contains(out.String(), "Next hold:") != wantNextHold {
				t.Fatal("existing next-hold continuation changed", out.String())
			}
		})
	}
}

func boolCount(value bool) int {
	if value {
		return 1
	}
	return 0
}

func TestRepairDocumentCommands(t *testing.T) {
	f, _ := productionHoldChain(t, false, "inline")
	h := f.listAndWait(t, 1)
	raw, err := os.ReadFile("../../docs/operations.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(raw), "## Wait, retry and assist\n")
	if !ok {
		t.Fatal("repair section missing")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	script := docShell(t, section)
	script = strings.ReplaceAll(script, "\\\n", " ")
	script = strings.NewReplacer("<run>", f.status.run.ID, "<step>", h.Step, "<pod-uid>", h.PodUID, "<generation>", strconv.FormatInt(h.Generation, 10)).Replace(script)
	var commands []string
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "oberth ") {
			commands = append(commands, strings.TrimSpace(line))
		}
	}
	want := []string{"run wait", "run hold list", "run hold exec", "run patch", "run resume", "run wait"}
	if len(commands) != len(want) {
		t.Fatal("repair block must cover the whole loop", script)
	}
	for i, line := range commands {
		fields, err := readPrinted(t, line)
		if err != nil || fields["id"] != f.status.run.ID || !strings.HasPrefix(line, "oberth "+want[i]+" ") {
			t.Fatal("documented command failed the CLI parser", line, fields, err)
		}
		checkRepairDocumentStep(t, line, fields, h.Step)
		words, ok := shellWords(line)
		if !ok {
			t.Fatal("documented command is not shell-copyable", line)
		}
		if i == len(commands)-1 {
			finishRepairDocumentRun(t, f)
		}
		f.run(t, 0, words[1:]...)
	}
}

func finishRepairDocumentRun(t *testing.T, f *productionChain) {
	t.Helper()
	r, err := f.status.owner.c.store.Run(t.Context(), f.status.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.status.owner.c.store.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
}

func checkRepairDocumentStep(t *testing.T, line string, fields map[string]string, step string) {
	t.Helper()
	if strings.HasPrefix(line, "oberth run patch ") && fields["step"] != step {
		t.Fatal("documented patch must select the held step", fields)
	}
}
