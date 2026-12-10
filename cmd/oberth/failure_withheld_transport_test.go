package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type capturedFailureCase struct {
	name, reason, message string
	code                  int32
	conditionReason       string
	withheld              bool
}

func TestCapturedFailureGuidanceAcrossTransports(t *testing.T) {
	t.Parallel()
	for _, tc := range []capturedFailureCase{
		{"exit-only", "Error", "", 1, "", false},
		{"terminal-conditions", "Error", "", 1, "PodFailed", false},
		{"completed-conditions", "Error", "", 1, "PodCompleted", false},
		{"walk-events", "Error", "", 1, "ContainersNotReady", false},
		{"cold-image", "Error", "", 1, "ContainersNotReady", false},
		{"prior-success", "Error", "", 1, "ContainersNotReady", false},
		{"oom", "OOMKilled", "memory cgroup exceeded RAW_SENTINEL", 137, "PodCompleted", true},
		{"evicted", "Error", "", 137, "PodCompleted", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t)
		})
	}
}

func (tc capturedFailureCase) check(t *testing.T) {
	t.Helper()
	document := strings.Replace(starterWorkflow(), "entrypoint: build", "entrypoint: pipeline", 1)
	document = strings.Replace(document, "  templates:\n", "  templates:\n    - name: pipeline\n      dag:\n        tasks:\n          - {name: setup, template: build}\n          - {name: build, template: build, dependencies: [setup]}\n", 1)
	reader, run := realServerLogReaderFor(t, document, "22152215221522152215221522152215")
	out := tc.capture(t, reader, run)
	svc := failedMainLogService(t, reader)
	upstream, _, _ := strings.Cut(run.Repo, "/")
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "reader", AuthMethod: "bearer", Scope: []string{upstream}}, CredentialID: "credential"}
	app, _, _ := fixtureCaller(t, svc.Bindings(), caller)
	checkFailureTransports(t, app, run.ID, tc.checkGuidance)

	caller.Actor.Admin = true
	t.Run("admin", func(t *testing.T) {
		app, _, _ := fixtureCaller(t, svc.Bindings(), caller)
		checkFailureTransports(t, app, run.ID, func(t *testing.T, data string) {
			t.Helper()
			if !strings.Contains(data, "Container main: "+tc.reason+" exit ") || strings.Contains(data, "detail withheld:") || strings.Contains(data, "read the step log") {
				t.Error("admin evidence or guidance changed")
			}
		})
	})
	raw := readCapturedFailure(t, svc, caller, run.ID)
	if !strings.HasSuffix(raw.Detail, "Failure evidence:\n"+out.Diagnostic.Evidence) || !strings.HasSuffix(raw.Steps[1].Detail, "Failure evidence:\n"+out.Steps[1].Diagnostic.Evidence) || strings.Contains(raw.Detail, "detail withheld:") {
		t.Error("admin evidence changed")
	}
}

func (tc capturedFailureCase) capture(t *testing.T, reader serverLogs, run stateport.Run) argojob.Observation {
	t.Helper()
	w, n, p := capturedFailurePod()
	n.Phase, n.Message = wf.NodeFailed, "main: Error (exit code 1)"
	if tc.name == "oom" {
		n.Message = "main: OOMKilled (exit code 137): " + tc.message
	}
	n.Name, n.BoundaryID = w.Name+".build", w.Name
	n.StartedAt, n.FinishedAt = meta.NewTime(time.Unix(100, 0)), meta.NewTime(time.Unix(101, 0))
	p.Annotations["workflows.argoproj.io/node-name"] = n.Name
	w.Status.Message = "child '" + n.ID + "' failed"
	w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, wf.Nodes{
		n.ID: n,
		"setup": {ID: "setup", Name: w.Name + ".setup", TemplateName: "build", BoundaryID: w.Name, Type: wf.NodeTypePod, Phase: wf.NodeSucceeded,
			StartedAt: meta.NewTime(time.Unix(90, 0)), FinishedAt: meta.NewTime(time.Unix(91, 0))},
		w.Name: {ID: w.Name, Name: w.Name, TemplateName: "pipeline", Type: wf.NodeTypeDAG, Phase: wf.NodeFailed, Message: w.Status.Message, Children: []string{"setup", n.ID}},
	}
	tc.preparePod(p)

	out, err := argojob.Project(t.Context(), argojob.Projection{Plan: run.Admission.Plan, Workflow: w, Pods: []*core.Pod{p}, Events: tc.events(w, p)})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{"walk-events": 11, "cold-image": 12, "prior-success": 11}[tc.name]; want != 0 && len(out.Diagnostic.FailureFacts) != want {
		t.Fatal("fixture did not capture expected event and exit facts", out.Diagnostic)
	}
	if len(out.Steps) != 2 || out.Steps[0].Status != stepmodel.StepPassed || out.Steps[1].Status != stepmodel.StepFailed {
		t.Fatal("fixture needs a passing sibling before the failed step", out.Steps)
	}
	if err := reader.owner.c.store.SaveProgress(t.Context(), run.ID, stateport.Progress{Steps: out.Steps}); err != nil {
		t.Fatal(err)
	}
	reader.finishCapturedPod(t, run, w, out)
	return out
}

func checkFailureTransports(t *testing.T, app application, id string, check func(*testing.T, string)) {
	t.Helper()
	output, diagnostic := &bytes.Buffer{}, &bytes.Buffer{}
	app.out, app.diagnostic = output, diagnostic
	t.Run("CLI", func(t *testing.T) {
		output.Reset()
		if code := app.run(t.Context(), []string{"run", "get", id, "--detail"}); code != 0 {
			t.Fatal(code, diagnostic.String())
		}
		check(t, output.String())
	})
	t.Run("REST-web", func(t *testing.T) {
		req := httptest.NewRequest("GET", "https://127.0.0.1/api/runs/"+id, nil)
		req.Header.Set("Authorization", "Bearer valid")
		res, err := app.config.Transport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 {
			t.Fatal(res.StatusCode, err, string(data))
		}
		check(t, string(data))
	})
	for _, tool := range []string{"run_get", "run_wait"} {
		t.Run("MCP-"+tool, func(t *testing.T) {
			check(t, capturedFailureMCP(t, app, id, tool))
		})
	}
}

func (tc capturedFailureCase) checkGuidance(t *testing.T, data string) {
	t.Helper()
	if strings.Contains(data, "detail withheld: admin only") != tc.withheld || strings.Contains(data, "ask the operator for the raw evidence") != tc.withheld || strings.Contains(data, "read the step log") == tc.withheld {
		t.Errorf("wrong guidance: want withheld=%v; got withheld=%v, step-log=%v", tc.withheld, strings.Contains(data, "detail withheld: admin only"), strings.Contains(data, "read the step log"))
	}
	if tc.name == "walk-events" || tc.name == "cold-image" || tc.name == "prior-success" {
		checkScopedFactLines(t, data)
	}
	for _, private := range []string{"RAW_SENTINEL", "Container main:", "Pod condition", "child '", "Workflow event"} {
		if strings.Contains(data, private) {
			t.Errorf("raw text reached scoped reader: %s", private)
		}
	}
}

func checkScopedFactLines(t *testing.T, data string) {
	t.Helper()
	for _, line := range strings.Split(strings.ReplaceAll(data, `\n`, "\n"), "\n") {
		if text := strings.TrimSpace(line); text == "Workflow" || text == "Pod" {
			t.Errorf("empty fact line: %s", text)
		}
	}
	if strings.Contains(data, "Pod Error exit 1") {
		t.Error("redundant Error in exit line")
	}
	if !strings.Contains(data, "Pod exit 1") {
		t.Error("exit fact missing")
	}
}

func capturedFailureMCP(t *testing.T, app application, id, tool string) string {
	t.Helper()
	params, _ := json.Marshal(map[string]any{"name": tool, "arguments": map[string]any{"id": id}})
	params, err := apicontract.WithClientMetadata(params)
	if err != nil {
		t.Fatal(err)
	}
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`"review"`), Method: "tools/call", Params: params}
	data, _ := json.Marshal(wire)
	req := httptest.NewRequest("POST", "https://127.0.0.1/mcp", bytes.NewReader(data))
	req.Header = wire.Headers()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer valid")
	res, err := app.config.Transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	payload, refused, _, err := apicontract.ToolPayloadForID(body, wire.ID)
	if err != nil || refused {
		t.Fatal(err, refused, string(body))
	}
	return string(payload)
}

func conditionMessage(reason string) string {
	if reason == "ContainersNotReady" {
		return "containers with unready status: [main]"
	}
	return ""
}

func (tc capturedFailureCase) preparePod(p *core.Pod) {
	p.Status.Phase = core.PodFailed
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", Image: "golang:1.24-alpine", ImageID: "sha256:fixture", ContainerID: "containerd://fixture", RestartCount: 1,
		State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Reason: tc.reason, ExitCode: tc.code, Message: tc.message,
			StartedAt: meta.NewTime(time.Unix(100, 0)), FinishedAt: meta.NewTime(time.Unix(101, 0))}}}}
	if tc.name == "cold-image" {
		p.Status.ContainerStatuses[0].Image = "busybox:1.36.1-musl"
	}
	if tc.conditionReason != "" {
		p.Status.Conditions = []core.PodCondition{
			{Type: core.PodReadyToStartContainers, Status: core.ConditionFalse, Reason: "PodSandboxNotReady", Message: "pod sandbox is not ready"},
			{Type: core.PodScheduled, Status: core.ConditionTrue},
			{Type: core.PodInitialized, Status: core.ConditionTrue},
			{Type: core.PodReady, Status: core.ConditionFalse, Reason: tc.conditionReason, Message: conditionMessage(tc.conditionReason)},
			{Type: core.ContainersReady, Status: core.ConditionFalse, Reason: tc.conditionReason, Message: conditionMessage(tc.conditionReason)},
		}
	}
	if tc.name == "evicted" {
		p.Status.Reason, p.Status.Message = "Evicted", "node memory below threshold RAW_SENTINEL"
	}
}

func (tc capturedFailureCase) events(w *wf.Workflow, p *core.Pod) []core.Event {
	var events []core.Event
	switch tc.name {
	case "walk-events", "cold-image", "prior-success", "oom", "evicted":
		workflowMessages := map[string]string{"WorkflowRunning": "Workflow Running", "WorkflowNodeRunning": "Running node main", "WorkflowNodeFailed": "Failed node " + w.Name + ": " + w.Status.Message, "WorkflowFailed": w.Status.Message}
		workflowMessages["WorkflowNodeSucceeded"] = "Succeeded node " + w.Name + ".setup"
		for reason, message := range workflowMessages {
			events = append(events, core.Event{ObjectMeta: meta.ObjectMeta{Namespace: w.Namespace}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: w.Namespace, UID: w.UID}, Reason: reason, Message: message})
		}
		podMessages := map[string]string{
			"Scheduled": "Successfully assigned ci/build to worker",
			"Pulled":    `Container image "` + p.Status.ContainerStatuses[0].Image + `" already present on machine`,
			"Created":   "Created container: main",
			"Started":   "Started container main",
			"BackOff":   "Back-off restarting failed container main in pod build_ci(own-pod)",
		}
		if tc.name == "cold-image" {
			podMessages["Pulling"] = `Pulling image "busybox:1.36.1-musl"`
			podMessages["Pulled"] = `Successfully pulled image "busybox:1.36.1-musl" in 1s (1s including waiting). Image size: 8388608 bytes.`
		}
		for reason, message := range podMessages {
			eventType := core.EventTypeNormal
			if reason == "BackOff" {
				eventType = core.EventTypeWarning
			}
			events = append(events, core.Event{ObjectMeta: meta.ObjectMeta{Namespace: p.Namespace}, InvolvedObject: core.ObjectReference{Kind: "Pod", Namespace: p.Namespace, UID: p.UID}, Reason: reason, Type: eventType, Count: 1, FirstTimestamp: meta.NewTime(time.Unix(100, 0)), LastTimestamp: meta.NewTime(time.Unix(102, 0)), Message: message})
		}
	}
	return events
}
