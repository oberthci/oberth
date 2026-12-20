package controller

import (
	"encoding/json"
	"github.com/argoproj/argo-workflows/v4/config"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/argoproj/argo-workflows/v4/workflow/common"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDelta2NativeHeldEvidenceShapes(t *testing.T) {
	t.Setenv("INFORMER_WRITE_BACK", "true")
	for _, name := range []string{"parent", "dynamic"} {
		t.Run(name, func(t *testing.T) {
			dir := os.Getenv("OBERTH_HOLD_CONTROLLER_CASES")
			raw, err := os.ReadFile(filepath.Join(dir, name+"-input.json"))
			if err != nil {
				t.Fatal(err)
			}
			var w wf.Workflow
			if err = json.Unmarshal(raw, &w); err != nil {
				t.Fatal(err)
			}
			w.Name = "comparison"
			w.GenerateName = ""
			w.Namespace = "default"
			sa := defaultServiceAccount.DeepCopy()
			sa.Name = w.Spec.Executor.ServiceAccountName
			ctx := logging.TestContext(t.Context())
			cancel, c := newController(ctx, &w, sa, defaultServiceAccount, func(c *WorkflowController) {
				c.eventRecorderManager = &testEventRecorderManager{eventRecorder: record.NewFakeRecorder(10000)}
				c.Config.Images["example.test/build:1"] = config.Image{Cmd: []string{}}
				c.Config.Images["oberth.ci/helper:1"] = config.Image{Cmd: []string{}}
			})
			defer cancel()
			woc := newWorkflowOperationCtx(ctx, &w, c)
			wrapped := map[string]bool{}
			for range 20 {
				woc.operate(ctx)
				pods, err := c.kubeclientset.CoreV1().Pods(w.Namespace).List(ctx, meta.ListOptions{})
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range pods.Items {
					for _, cn := range p.Spec.Containers {
						if cn.Name == "main" {
							wrapped[p.Annotations[common.AnnotationKeyNodeName]] = strings.Contains(strings.Join(append(cn.Command, cn.Args...), " "), "/oberth-hold/bin/oberth-hold")
						}
					}
				}
				makePodsPhase(ctx, woc, core.PodSucceeded, func(p *core.Pod, _ *wfOperationCtx) {
					node := p.Annotations[common.AnnotationKeyNodeName]
					fail := name == "parent" && node == "comparison.group(0).build" || name == "dynamic" && node == "comparison.loop(0:x).build"
					code := int32(0)
					if fail {
						p.Status.Phase = core.PodFailed
						code = 7
					}
					p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: code}}}, {Name: "wait", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 0}}}}
				})
				if woc.wf.Status.Phase.Completed() {
					break
				}
			}
			if woc.wf.Status.Phase != wf.WorkflowSucceeded {
				t.Fatalf("native did not pass: %s %s", woc.wf.Status.Phase, woc.wf.Status.Message)
			}
			failed, passed := 0, 0
			for _, n := range woc.wf.Status.Nodes {
				if n.Type == wf.NodeTypePod {
					t.Logf("native %s=%s wrapped=%v", n.Name, n.Phase, wrapped[n.Name])
					if wrapped[n.Name] {
						t.Fatalf("native Pod wrapped despite ineligibility: %s", n.Name)
					}
					if n.Phase == wf.NodeFailed {
						failed++
					}
					if n.Phase == wf.NodeSucceeded {
						passed++
					}
				}
			}
			wantPassed := 1
			if name == "dynamic" {
				wantPassed = 2
			}
			if failed != 1 || passed != wantPassed {
				t.Fatal("wrong native leaf outcomes", failed, passed)
			}
			raw, err = json.MarshalIndent(woc.wf, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(dir, name+"-native.json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// An omitted waiter is still a native child of the DAG. The controller must
// settle the boundary, run the failure dependency and finish the exit handler.
func TestOberthHoldCleanupWithWaiter(t *testing.T) {
	t.Setenv("INFORMER_WRITE_BACK", "true")
	raw, err := os.ReadFile(os.Getenv("OBERTH_HOLD_CLEANUP_INPUT"))
	if err != nil {
		t.Fatal(err)
	}
	var w wf.Workflow
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	w.Namespace = defaultServiceAccount.Namespace
	ids := map[string]string{}
	for id, n := range w.Status.Nodes {
		ids[id] = w.NodeID(n.Name)
	}
	nodes := wf.Nodes{}
	for id, n := range w.Status.Nodes {
		n.ID, n.BoundaryID = ids[id], ids[n.BoundaryID]
		for i, child := range n.Children {
			n.Children[i] = ids[child]
		}
		nodes[n.ID] = n
	}
	w.Status.Nodes = nodes
	ctx := logging.TestContext(t.Context())
	cancel, c := newController(ctx, &w, defaultServiceAccount, func(c *WorkflowController) {
		c.eventRecorderManager = &testEventRecorderManager{eventRecorder: record.NewFakeRecorder(10000)}
	})
	defer cancel()
	woc := newWorkflowOperationCtx(ctx, &w, c)
	started := map[string]bool{}
	for range 12 {
		woc.operate(ctx)
		pods, err := c.kubeclientset.CoreV1().Pods(w.Namespace).List(ctx, meta.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, pod := range pods.Items {
			started[pod.Annotations[common.AnnotationKeyNodeName]] = true
		}
		if woc.wf.Status.Phase.Completed() {
			break
		}
		makePodsPhase(ctx, woc, core.PodSucceeded)
		woc = newWorkflowOperationCtx(ctx, woc.wf, c)
	}
	if len(started) != 2 || !started[w.Name+".cleanup"] || !started[w.Name+".onExit"] || woc.wf.Status.Phase != wf.WorkflowFailed {
		t.Fatal("unexpected cleanup execution", started, woc.wf.Status.Phase, woc.wf.Status.Message)
	}
}

func TestOberthHoldPauseWhileReceiptPending(t *testing.T) {
	t.Setenv("INFORMER_WRITE_BACK", "true")
	file, w := holdPauseControllerInput(t)
	// Recreate the same three initial Pods natively, before applying the observer decision.
	suspend := w.Spec.Suspend
	w.Spec.Suspend = nil
	w.Status = wf.WorkflowStatus{}
	w.Namespace = "default"
	sa := defaultServiceAccount.DeepCopy()
	sa.Name = w.Spec.Executor.ServiceAccountName
	ctx := logging.TestContext(t.Context())
	cancel, c := newController(ctx, &w, sa, defaultServiceAccount, func(c *WorkflowController) {
		c.eventRecorderManager = &testEventRecorderManager{eventRecorder: record.NewFakeRecorder(10000)}
		c.Config.Images["example.test/build:1"] = config.Image{Cmd: []string{}}
		c.Config.Images["oberth.ci/helper:1"] = config.Image{Cmd: []string{}}
	})
	defer cancel()
	woc := newWorkflowOperationCtx(ctx, &w, c)
	woc.operate(ctx)
	setPodPhases(ctx, woc, func(n *wf.NodeStatus) core.PodPhase {
		if n.Name == w.Name+".done" {
			return core.PodSucceeded
		}
		return core.PodRunning
	})
	woc = newWorkflowOperationCtx(ctx, woc.wf, c)
	woc.operate(ctx)
	phase := func(s string) wf.NodePhase { return woc.wf.Status.Nodes[woc.wf.NodeID(w.Name+"."+s)].Phase }
	for name, want := range map[string]wf.NodePhase{"held": wf.NodeRunning, "done": wf.NodeSucceeded, "peer": wf.NodeRunning, "later": ""} {
		if got := phase(name); got != want {
			t.Fatalf("phase of %s before hold = %s, want %s: %s", name, got, want, woc.wf.Status.Message)
		}
	}
	woc.wf.Spec.Suspend = suspend
	setPodPhases(ctx, woc, func(n *wf.NodeStatus) core.PodPhase {
		if n.Name == w.Name+".peer" {
			return core.PodSucceeded
		}
		return ""
	})
	woc = newWorkflowOperationCtx(ctx, woc.wf, c)
	woc.operate(ctx)
	if phase("held") != wf.NodeRunning || phase("peer") != wf.NodeSucceeded {
		t.Fatal("did not preserve held Pod or drain the peer", phase("held"), phase("peer"))
	}
	pods, err := c.kubeclientset.CoreV1().Pods(w.Namespace).List(ctx, meta.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	result := "later absent"
	for _, p := range pods.Items {
		if p.Annotations[common.AnnotationKeyNodeName] == w.Name+".later" {
			result = "later started"
		}
	}
	if err = os.WriteFile(file+".started", []byte(result), 0600); err != nil {
		t.Fatal(err)
	}
}

func holdPauseControllerInput(t *testing.T) (string, wf.Workflow) {
	t.Helper()
	file := os.Getenv("OBERTH_HOLD_PAUSE_INPUT")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var w wf.Workflow
	if err = json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	return file, w
}
