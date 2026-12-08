package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/service"
	core "k8s.io/api/core/v1"
)

type capturedFailureCase struct {
	name, reason, message string
	code                  int32
	conditionReason       string
	withheld              bool
}

func TestCapturedFailureGuidanceAcrossTransports(t *testing.T) {
	for _, tc := range []capturedFailureCase{
		{"exit-only", "Error", "", 1, "", false},
		{"terminal-conditions", "Error", "", 1, "PodFailed", false},
		{"completed-conditions", "Error", "", 1, "PodCompleted", false},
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
	reader, run := realServerLogReaderFor(t, starterWorkflow(), "22152215221522152215221522152215")
	w, n, p := capturedFailurePod()
	n.Phase, n.Message = wf.NodeFailed, "main: Error (exit code 1)"
	if tc.name == "oom" {
		n.Message = "main: OOMKilled (exit code 137): " + tc.message
	}
	w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, wf.Nodes{n.ID: n}
	p.Status.Phase = core.PodFailed
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Reason: tc.reason, ExitCode: tc.code, Message: tc.message}}}}
	if tc.conditionReason != "" {
		p.Status.Conditions = []core.PodCondition{
			{Type: core.PodReady, Status: core.ConditionFalse, Reason: tc.conditionReason},
			{Type: core.ContainersReady, Status: core.ConditionFalse, Reason: tc.conditionReason},
		}
	}
	if tc.name == "evicted" {
		p.Status.Reason, p.Status.Message = "Evicted", "node memory below threshold RAW_SENTINEL"
	}
	out, err := argojob.Project(t.Context(), argojob.Projection{Plan: run.Admission.Plan, Workflow: w, Pods: []*core.Pod{p}})
	if err != nil {
		t.Fatal(err)
	}
	saveReaderStep(t, reader, run, out.Steps[0])
	reader.finishCapturedPod(t, run, w, out)
	svc := failedMainLogService(t, reader)
	upstream, _, _ := strings.Cut(run.Repo, "/")
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "reader", AuthMethod: "bearer", Scope: []string{upstream}}, CredentialID: "credential"}
	tc.checkTransports(t, svc, caller, run.ID)

	caller.Actor.Admin = true
	raw := readCapturedFailure(t, svc, caller, run.ID)
	if !strings.Contains(raw.Steps[0].Detail, out.Steps[0].Diagnostic.Evidence) {
		t.Error("admin evidence changed")
	}
}

func (tc capturedFailureCase) checkTransports(t *testing.T, svc *service.Service, caller apicontract.Caller, id string) {
	t.Helper()
	app, output, diagnostic := fixtureCaller(t, svc.Bindings(), caller)
	check := tc.checkGuidance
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
	t.Run("MCP", func(t *testing.T) {
		params, _ := json.Marshal(map[string]any{"name": "run_get", "arguments": map[string]any{"id": id}})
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
		check(t, string(payload))
	})
}

func (tc capturedFailureCase) checkGuidance(t *testing.T, data string) {
	t.Helper()
	if strings.Contains(data, "detail withheld: admin only") != tc.withheld || strings.Contains(data, "read the step log") == tc.withheld {
		t.Errorf("wrong guidance: want withheld=%v; got withheld=%v, step-log=%v", tc.withheld, strings.Contains(data, "detail withheld: admin only"), strings.Contains(data, "read the step log"))
	}
	if strings.Contains(data, "RAW_SENTINEL") || strings.Contains(data, "Container main:") || strings.Contains(data, "Pod condition") {
		t.Errorf("raw text reached scoped reader")
	}
}
