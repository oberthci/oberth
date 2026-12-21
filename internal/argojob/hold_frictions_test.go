package argojob

import (
	"path/filepath"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestMissingInspectionProgramReportsFailedStart(t *testing.T) {
	r, _ := testHoldCommandRuntime(t)
	o, path := startTestHoldOwner(t, r)
	missing := filepath.Join(t.TempDir(), "absent-program")
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, Generation: 1, OperationID: "missing-program", UID: "uid", Op: "exec", Argv: []string{missing}})
	frame := finalHold(t, next)
	result, err := holdExecResult(ExecResult{}, frame, "exec", nil)
	if frame.Type != "start_failed" || result.ExitCode == 0 || err == nil || !strings.Contains(publicerr.Classify(err).Reason(), "could not start") {
		t.Fatal("missing program reported success", frame, result, err)
	}
	o.mu.Lock()
	children := len(o.children)
	o.mu.Unlock()
	if children != 0 {
		t.Fatal("failed start registered an inspection", children)
	}
	t.Logf("missing executable: frame=%s exit=%d refusal=%v", frame.Type, result.ExitCode, err)
}

func TestUnresolvedSiblingRefusalsNameTheWork(t *testing.T) {
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "flow"}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{
		"pending": {ID: "pending", Name: "flow.check", Type: wf.NodeTypePod},
	}}}
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pending-pod"}, Status: core.PodStatus{Phase: core.PodUnknown}}
	_, fromErr := fromStepNode(w, fromStepInput{})
	for _, tc := range []struct {
		err  error
		name string
	}{
		{inPodNativeReceipts(w, nil, nil, nil), "check"},
		{inPodReceipts([]*core.Pod{p}, nil, nil, nil), "pending-pod"},
		{fromErr, "check"},
	} {
		e := publicerr.Classify(holdActionError(tc.err))
		if e.Reason() != "run is still finishing" || !strings.Contains(e.Detail, tc.name) || !strings.Contains(e.Remedy(), "run_wait") {
			t.Fatal("unresolved work lost its name or wait", e)
		}
	}
}

func TestFinishingWorkflowNamesUnfinishedSteps(t *testing.T) {
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "flow", Finalizers: []string{nativebinding.RecordFinalizer}}, Status: wf.WorkflowStatus{Phase: wf.WorkflowFailed, Nodes: wf.Nodes{
		"a": {ID: "a", Name: "flow.compile", Type: wf.NodeTypePod, Phase: wf.NodeRunning},
		"b": {ID: "b", Name: "flow.check", Type: wf.NodeTypePod, Phase: wf.NodePending},
		"c": {ID: "c", Name: "flow.done", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded},
	}}}
	p := publicerr.Classify(resumableWorkflow(w))
	t.Logf("terminal resume refusal: %v", p)
	if !strings.Contains(p.Detail, "compile") || !strings.Contains(p.Detail, "check") || strings.Contains(p.Detail, "done") || !strings.Contains(p.Remedy(), "run_wait") {
		t.Fatal("finishing workflow omitted unfinished step names", p)
	}
}
