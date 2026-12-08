package main

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	core "k8s.io/api/core/v1"
)

func TestCapturedExitOnlyPointsToStepLog(t *testing.T) {
	reader, run := realServerLogReaderFor(t, starterWorkflow(), "22152215221522152215221522152215")
	w, n, p := capturedFailurePod()
	n.Phase, n.Message = wf.NodeFailed, "main: Error (exit code 1)"
	w.Status.Phase, w.Status.Nodes = wf.WorkflowFailed, wf.Nodes{n.ID: n}
	p.Status.Phase = core.PodFailed
	p.Status.Conditions = []core.PodCondition{
		{Type: core.PodReady, Status: core.ConditionFalse, Reason: "PodCompleted"},
		{Type: core.ContainersReady, Status: core.ConditionFalse, Reason: "PodCompleted"},
	}
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Reason: "Error", ExitCode: 1}}}}
	out, err := argojob.Project(t.Context(), argojob.Projection{Plan: run.Admission.Plan, Workflow: w, Pods: []*core.Pod{p}})
	if err != nil {
		t.Fatal(err)
	}
	saveReaderStep(t, reader, run, out.Steps[0])
	reader.finishCapturedPod(t, run, w, out)
	svc := failedMainLogService(t, reader)
	upstream, _, _ := strings.Cut(run.Repo, "/")
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "reader", AuthMethod: "cert", Scope: []string{upstream}}}
	scoped := readCapturedFailure(t, svc, caller, run.ID)
	for _, detail := range []string{scoped.Detail, scoped.Steps[0].Detail} {
		if strings.Contains(detail, "detail withheld") || strings.Contains(detail, "Container main:") || !strings.Contains(detail, "read the step log") || !strings.Contains(detail, "Pod Error exit 1") {
			t.Fatal("routine captured failure misdirected scoped reader", detail)
		}
	}
	caller.Actor.Admin = true
	raw := readCapturedFailure(t, svc, caller, run.ID)
	if !strings.Contains(raw.Detail, out.Diagnostic.Evidence) || !strings.Contains(raw.Steps[0].Detail, out.Steps[0].Diagnostic.Evidence) {
		t.Fatal("admin lost raw evidence", raw)
	}
}
