package controller

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/argoproj/argo-workflows/v4/config"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/argoproj/argo-workflows/v4/workflow/common"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
)

func TestOberthFinalRetryHold(t *testing.T) {
	t.Setenv("INFORMER_WRITE_BACK", "true")
	for _, policy := range []wf.RetryPolicy{wf.RetryPolicyOnFailure, wf.RetryPolicyAlways} {
		t.Run(string(policy), func(t *testing.T) { finalRetryHold(t, policy) })
	}
}

func finalRetryHold(t *testing.T, policy wf.RetryPolicy) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(os.Getenv("OBERTH_FINAL_RETRY_CASES"), string(policy)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var w wf.Workflow
	if err = json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	w.Name, w.GenerateName, w.Namespace = "retryhold", "", "default"
	sa := defaultServiceAccount.DeepCopy()
	sa.Name = w.Spec.Executor.ServiceAccountName
	ctx := logging.TestContext(t.Context())
	cancel, c := newController(ctx, &w, sa, defaultServiceAccount, func(c *WorkflowController) {
		c.eventRecorderManager = &testEventRecorderManager{eventRecorder: record.NewFakeRecorder(10000)}
		c.Config.Images["example.test/shell:1"] = config.Image{Cmd: []string{}}
		c.Config.Images["oberth.ci/helper:1"] = config.Image{Cmd: []string{}}
	})
	defer cancel()
	woc := newWorkflowOperationCtx(ctx, &w, c)
	// Host commands share the fix, while each native Pod has private helper state.
	fix, err := os.MkdirTemp("", "retry-fix-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(fix) })
	for attempt := 0; attempt < 3; attempt++ {
		p := finalRetryPod(t, ctx, woc, attempt)
		main := p.Spec.Containers[slices.IndexFunc(p.Spec.Containers, func(c core.Container) bool { return c.Name == "main" })]
		values := map[string]string{}
		for _, v := range main.Env {
			values[v.Name] = v.Value
		}
		if values["OBERTH_HOLD_ATTEMPT"] != strconv.Itoa(attempt) || values["OBERTH_HOLD_LIMIT"] != "2" {
			t.Fatal("native controller did not resolve retry declaration", values)
		}
		root, err := os.MkdirTemp("", "retry-hold-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		index := slices.Index(main.Command, "/oberth-hold/bin/oberth-hold")
		if index < 0 {
			t.Fatal("native main lacks the hold wrapper", main.Command)
		}
		argv := append(slices.Clone(main.Command[index+1:]), main.Args...)
		if script := w.GetTemplateByName("validate").Script; script != nil {
			source := filepath.Join(root, "script")
			if err := os.WriteFile(source, []byte(script.Source), 0600); err != nil {
				t.Fatal(err)
			}
			for i := range argv {
				if argv[i] == common.ExecutorScriptSourcePath {
					argv[i] = source
				}
			}
		}
		command := finalRetryCommand(t, root, values, argv)
		command.Env = append(command.Env, "RETRYHOLD_FIX_ROOT="+fix)
		if attempt < 2 {
			// A wrong early hold expires through an injected clock and then fails
			// this assertion; it cannot stall the oracle on a wall-clock timeout.
			command.Env = append(command.Env, "OBERTH_FINAL_RETRY_EARLY=1")
			out, err := command.CombinedOutput()
			if err == nil || command.ProcessState.ExitCode() != 7 || bytes.Contains(out, []byte("held for a fix")) {
				t.Fatal("earlier attempt did not fail natively without holding", attempt, err, string(out))
			}
			finalRetryPhase(ctx, woc, core.PodFailed, 7)
			continue
		}
		finalRetryFix(t, ctx, woc, command, root, values, fix)
	}
	for range 10 {
		woc.operate(ctx)
		if woc.wf.Status.Phase.Completed() {
			break
		}
	}
	pods, err := c.kubeclientset.CoreV1().Pods(w.Namespace).List(ctx, meta.ListOptions{})
	if err != nil || len(pods.Items) != 3 || woc.wf.Status.Phase != wf.WorkflowSucceeded {
		t.Fatal("resume did not finish the same final native attempt", woc.wf.Status, len(pods.Items), err)
	}
	failed, passed := 0, 0
	for _, n := range woc.wf.Status.Nodes {
		if n.Type == wf.NodeTypePod {
			if n.Phase == wf.NodeFailed {
				failed++
			}
			if n.Phase == wf.NodeSucceeded {
				passed++
			}
		}
	}
	commands, err := os.ReadFile(filepath.Join(fix, "commands"))
	if err != nil || string(commands) != "run\nrun\nrun\nrun\n" || failed != 2 || passed != 1 {
		t.Fatal("wrong native failures or explicit resume count", failed, passed, string(commands), err)
	}
	t.Log("two native failures; third failure held; exec/fix/resume once; same final Pod passed; three Pods total")
}

func finalRetryPod(t *testing.T, ctx context.Context, woc *wfOperationCtx, attempt int) core.Pod {
	t.Helper()
	for range 10 {
		// Move completed native timestamps past backoff without sleeping.
		for id, n := range woc.wf.Status.Nodes {
			if n.Fulfilled() {
				n.FinishedAt.Time = n.FinishedAt.Add(-time.Hour)
				woc.wf.Status.Nodes[id] = n
			}
		}
		woc.operate(ctx)
		pods, err := woc.controller.kubeclientset.CoreV1().Pods(woc.wf.Namespace).List(ctx, meta.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pods.Items {
			if strings.HasSuffix(p.Annotations[common.AnnotationKeyNodeName], fmt.Sprintf("(%d)", attempt)) {
				return p
			}
		}
	}
	t.Fatal("native controller did not create attempt", attempt, woc.wf.Status)
	return core.Pod{}
}

func finalRetryCommand(t *testing.T, root string, values map[string]string, args []string) *exec.Cmd {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Getenv("OBERTH_FINAL_RETRY_HELPER"), "-test.run=^TestFinalRetryProcessEntry$", "-test.count=1")
	cmd.Env = append(os.Environ(), "GORACE=atexit_sleep_ms=0", "OBERTH_FINAL_RETRY_PROCESS=1", "OBERTH_FINAL_RETRY_ROOT="+root, "OBERTH_FINAL_RETRY_ARGS="+string(raw))
	for key, value := range values {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	cmd.Env = append(cmd.Env, "OBERTH_HOLD_POD_UID=uid")
	return cmd
}

func finalRetryPhase(ctx context.Context, woc *wfOperationCtx, phase core.PodPhase, code int32) {
	setPodPhases(ctx, woc, func(n *wf.NodeStatus) core.PodPhase {
		if n.Fulfilled() {
			return ""
		}
		n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr("")}}}
		woc.wf.Status.Nodes[n.ID] = *n
		woc.wf.Status.MarkTaskResultComplete(ctx, n.ID)
		return phase
	}, func(p *core.Pod, _ *wfOperationCtx) {
		p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: code}}}, {Name: "wait", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 0}}}}
	})
}

func finalRetryFix(t *testing.T, ctx context.Context, woc *wfOperationCtx, command *exec.Cmd, root string, values map[string]string, fix string) {
	t.Helper()
	stderr, err := command.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	line, err := bufio.NewReader(stderr).ReadString('\n')
	if err != nil || !strings.Contains(line, "command exited 7; held for a fix") {
		t.Fatal("third failure was not held", line, err)
	}
	setPodPhases(ctx, woc, func(n *wf.NodeStatus) core.PodPhase {
		if n.Fulfilled() {
			return ""
		}
		return core.PodRunning
	}, func(p *core.Pod, _ *wfOperationCtx) {
		p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}
	})
	for range 3 {
		woc.operate(ctx)
	}
	pods, err := woc.controller.kubeclientset.CoreV1().Pods(woc.wf.Namespace).List(ctx, meta.ListOptions{})
	if err != nil || len(pods.Items) != 3 || woc.wf.Status.Phase != wf.WorkflowRunning {
		t.Fatal("held final attempt scheduled work", woc.wf.Status.Phase, err)
	}
	for _, args := range [][]string{
		{"exec", "--pod-uid", "uid", "--generation", "1", "--operation-id", "fix", "--timeout-ms", "10000", "--", "sh", "-c", `cat "$1/commands"; touch "$1/fixed"`, "sh", fix},
		{"rerun", "--pod-uid", "uid", "--generation", "1", "--operation-id", "resume"},
	} {
		out, err := finalRetryCommand(t, root, values, args).CombinedOutput()
		if err != nil {
			t.Fatal("native final attempt action failed", args[0], err, string(out))
		}
		if args[0] == "exec" && !bytes.Contains(out, []byte("run\nrun\nrun\n")) {
			t.Fatal("exec did not inspect all three failures", string(out))
		}
	}
	_, _ = io.Copy(io.Discard, stderr)
	if err = command.Wait(); err != nil {
		t.Fatal("fixed final attempt failed", err)
	}
	finalRetryPhase(ctx, woc, core.PodSucceeded, 0)
}
