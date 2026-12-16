package argojob_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
)

func TestEvictionRawAbsentFromEarlierAttemptAfterPodGC(t *testing.T) {
	for _, podPresent := range []bool{true, false} {
		name := "deleted_pod"
		if podPresent {
			name = "present_pod_control"
		}
		t.Run(name, func(t *testing.T) { evictionRetryHistory(t, podPresent) })
	}
}

func evictionRetryHistory(t *testing.T, podPresent bool) {
	w := nativeWorkflow()
	plan := admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "build", Name: "build"}}}
	retry := wf.NodeStatus{ID: "retry", Name: w.Name + ".build", Type: wf.NodeTypeRetry, Children: []string{"one"}}
	one := nativeNode("one", ".build(0)", wf.NodeFailed, 1)
	raw := `Usage of EmptyDir volume "root-scratch" exceeds the limit "6553Mi". `
	one.Message = raw
	one.Outputs = &wf.Outputs{ExitCode: new("137")}
	w.Status.Nodes = wf.Nodes{"retry": retry, "one": one}
	p := nativePod(w, one, 137)
	p.Status.Reason, p.Status.Message = "Evicted", raw
	first := project(t, argojob.Projection{Plan: plan, Workflow: w, Pods: []*core.Pod{p}})
	if len(first.Steps) != 1 || first.Steps[0].Diagnostic.Cause != "emptydir_limit" || first.Nodes[0].Message != "Pod was evicted." {
		t.Fatalf("fixture did not capture sanitized eviction: %+v", first)
	}
	retry.Children = []string{"one", "two"}
	two := nativeNode("two", ".build(1)", wf.NodeFailed, 3)
	two.Outputs = &wf.Outputs{ExitCode: new("1")}
	w.Status.Phase = wf.WorkflowFailed
	w.Status.Nodes = wf.Nodes{"retry": retry, "one": one, "two": two}
	pods := []*core.Pod{nativePod(w, two, 1)}
	if podPresent {
		pods = append(pods, p)
	}
	second := project(t, argojob.Projection{Plan: plan, Workflow: w, Pods: pods, Previous: first.Steps, PreviousNodes: first.Nodes})
	if len(second.Steps) != 1 || second.Steps[0].DisplayReason != "exited with code 1" || second.Steps[0].FailureClass != stepmodel.FailureAuthor {
		t.Fatalf("new attempt inherited old eviction: %+v", second.Steps)
	}
	assertEvictionEarlierAttemptSanitized(t, second)
	persistEvictionRetryHistory(t, first, second)
}

func assertEvictionEarlierAttemptSanitized(t *testing.T, out argojob.Observation) {
	t.Helper()
	if len(out.Nodes) != 2 {
		t.Fatal("retry history lost retained native attempts", out.Nodes)
	}
	for _, n := range out.Nodes {
		if n.NodeID == "one" && n.Message != "Pod was evicted." {
			t.Errorf("deleted eviction Pod's raw text returned in old native attempt: %q", n.Message)
		}
	}
	b, err := json.Marshal(withoutFailureEvidence(out))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "Usage of EmptyDir") {
		t.Errorf("raw eviction returned in serialized observation: %s", b)
	}
}

func TestEvictionRetainedAcrossLaterRetries(t *testing.T) {
	w := nativeWorkflow()
	plan := admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "build", Name: "build"}}}
	retry := wf.NodeStatus{ID: "retry", Name: w.Name + ".build", Type: wf.NodeTypeRetry}
	var history []argojob.Observation
	var previous argojob.Observation
	for i, tc := range []struct {
		message, reason, cause string
		class                  stepmodel.FailureClass
		exit                   int
	}{
		{`Usage of EmptyDir volume "root-scratch" exceeds the limit "6553Mi". `, "Scratch volume full", "emptydir_limit", stepmodel.FailureAuthor, 137},
		{"", "exited with code 1", "", stepmodel.FailureAuthor, 1},
		{"Pod was rejected: The node had condition: [PIDPressure]. ", "node process pressure", "pid_pressure", stepmodel.FailureInfrastructure, 137},
		{"", "exited with code 2", "", stepmodel.FailureAuthor, 2},
	} {
		id := "attempt-" + strconv.Itoa(i)
		n := nativeNode(id, ".build("+strconv.Itoa(i)+")", wf.NodeFailed, int64(2*i+1))
		n.Message, n.Outputs = tc.message, &wf.Outputs{ExitCode: new(strconv.Itoa(tc.exit))}
		retry.Children = append(retry.Children, id)
		w.Status.Phase = wf.WorkflowFailed
		w.Status.Nodes["retry"], w.Status.Nodes[id] = retry, n
		p := nativePod(w, n, int32(tc.exit))
		if tc.message != "" {
			p.Status.Reason, p.Status.Message = "Evicted", tc.message
		}
		out := project(t, argojob.Projection{Plan: plan, Workflow: w, Pods: []*core.Pod{p}, Previous: previous.Steps, PreviousNodes: previous.Nodes})
		step := out.Steps[0]
		if step.DisplayReason != tc.reason || step.FailureClass != tc.class || step.Diagnostic.Cause != tc.cause || step.Diagnostic.NativeUID != string(p.UID) {
			t.Fatalf("attempt %d inherited another attempt's diagnosis: %+v", i, step)
		}
		assertEvictionRetryMessages(t, out)
		history, previous = append(history, out), out
	}
	persistEvictionRetryHistory(t, history...)
}

func assertEvictionRetryMessages(t *testing.T, out argojob.Observation) {
	t.Helper()
	if len(out.Nodes) != out.Steps[0].AttemptCount {
		t.Fatal("retry history lost retained native attempts", out.Nodes)
	}
	for _, n := range out.Nodes {
		want := ""
		if n.NodeID == "attempt-0" || n.NodeID == "attempt-2" {
			want = "Pod was evicted."
		}
		if n.Message != want {
			t.Errorf("attempt %s lost its own sanitized evidence: %q, want %q", n.NodeID, n.Message, want)
		}
	}
}

func persistEvictionRetryHistory(t *testing.T, observations ...argojob.Observation) {
	t.Helper()
	s, path := compositionStorePath(t)
	request := requestForProgress()
	registerCompositionRepository(t, s, request.Repo)
	prepared := compositionAdmission(t, "eviction-retry-history", request)
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: prepared}}})
	compositionOK(t, err)
	binding, err := newTestExecutor(t, argojob.Config{Workflows: &nativefake.Workflows{}, Runs: s}).Create(t.Context(), prepared)
	compositionOK(t, err)
	for _, out := range observations {
		sequence, err := s.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: binding.RunID, Nodes: len(out.Nodes)})
		compositionOK(t, err)
		compositionOK(t, s.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: binding.RunID, Sequence: sequence, Nodes: out.Nodes}))
		compositionOK(t, s.SaveProgress(t.Context(), binding.RunID, stateport.Progress{Steps: out.Steps}))
	}
	compositionOK(t, s.Close())
	reopened, err := store.Open(t.Context(), path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	defer func() { compositionOK(t, reopened.Close()) }()
	saved, err := reopened.Nodes(t.Context(), binding.RunID)
	compositionOK(t, err)
	last := observations[len(observations)-1]
	if len(saved) != len(last.Nodes) {
		t.Fatal("SQLite reopen lost retained native attempts", saved)
	}
	for _, n := range saved {
		if n.NodeID == "one" && n.Message != "Pod was evicted." {
			t.Errorf("SQLite reopen retained raw old-attempt eviction text: %q", n.Message)
		}
	}
	if len(observations) > 2 {
		last.Nodes = saved
		assertEvictionRetryMessages(t, last)
	}
}
