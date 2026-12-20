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
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
)

func TestOberthFinalRetryHold(t *testing.T) {
	t.Setenv("INFORMER_WRITE_BACK", "true")
	for _, policy := range []wf.RetryPolicy{wf.RetryPolicyOnTransientError, wf.RetryPolicyOnFailure, wf.RetryPolicyAlways} {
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
	defaultSA := defaultServiceAccount.DeepCopy()
	defaultSA.Namespace = w.Namespace
	sa := defaultSA.DeepCopy()
	sa.Name = w.Spec.Executor.ServiceAccountName
	ctx := logging.TestContext(t.Context())
	cancel, c := newController(ctx, &w, sa, defaultSA, func(c *WorkflowController) {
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
	passesOnRetry := os.Getenv("OBERTH_FINAL_RETRY_OUTCOME") == "passes-on-retry"
	for attempt := range 2 {
		p := finalRetryPod(t, ctx, woc, attempt)
		main := p.Spec.Containers[slices.IndexFunc(p.Spec.Containers, func(c core.Container) bool { return c.Name == "main" })]
		values := map[string]string{}
		for _, v := range main.Env {
			values[v.Name] = v.Value
		}
		if values["OBERTH_HOLD_ATTEMPT"] != strconv.Itoa(attempt) || values["OBERTH_HOLD_LIMIT"] != "1" {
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
		if passesOnRetry {
			command.Env = append(command.Env, "RETRYHOLD_PASS_ON_RETRY=1")
		}
		if attempt == 0 {
			finalRetryWithoutHold(t, command, root, 7)
			message := ""
			if policy == wf.RetryPolicyOnTransientError {
				// Argo reads the failed Pod's message when it classifies a transient failure.
				message = "i/o timeout"
			}
			finalRetryPhase(ctx, woc, core.PodFailed, 7, message)
		} else if passesOnRetry {
			finalRetryWithoutHold(t, command, root, 0)
			finalRetryPhase(ctx, woc, core.PodSucceeded, 0, "")
		} else {
			finalRetryFix(t, ctx, woc, command, root, values, fix)
		}
	}
	for range 10 {
		woc.operate(ctx)
		if woc.wf.Status.Phase.Completed() {
			break
		}
	}
	pods, err := c.kubeclientset.CoreV1().Pods(w.Namespace).List(ctx, meta.ListOptions{})
	if err != nil || len(pods.Items) != 2 || woc.wf.Status.Phase != wf.WorkflowSucceeded {
		t.Fatal("workflow did not finish with two native attempts", woc.wf.Status, len(pods.Items), err)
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
	want := "run\nrun\n"
	if !passesOnRetry {
		want += "run\n" // The explicit resume reruns in the second Pod.
	}
	if err != nil || string(commands) != want || failed != 1 || passed != 1 {
		t.Fatal("wrong native failures or explicit resume count", failed, passed, string(commands), err)
	}
	if passesOnRetry {
		for i := range pods.Items {
			// The fake API does not allocate Pod UIDs.
			pods.Items[i].UID = types.UID("pod-" + pods.Items[i].Name)
		}
		raw, err := json.Marshal(struct {
			Workflow *wf.Workflow
			Pods     []core.Pod
		}{woc.wf, pods.Items})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(os.Getenv("OBERTH_FINAL_RETRY_CASES"), string(policy)+"-result.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("workflow %s: %d Pods, %d failed, %d passed, %d command invocations", woc.wf.Status.Phase, len(pods.Items), failed, passed, strings.Count(string(commands), "\n"))
}

func finalRetryWithoutHold(t *testing.T, command *exec.Cmd, root string, exitCode int) []byte {
	t.Helper()
	// The fake clock makes an unexpected hold fail fast.
	command.Env = append(command.Env, "OBERTH_FINAL_RETRY_EARLY=1", "OBERTH_SHAPES_EARLY_EVIDENCE=1")
	out, err := command.CombinedOutput()
	if command.ProcessState == nil || command.ProcessState.ExitCode() != exitCode {
		t.Fatal("unexpected native command exit", exitCode, err, string(out))
	}
	raw, err := os.ReadFile(filepath.Join(root, "early-evidence.json"))
	if err != nil {
		t.Fatal(err)
	}
	var evidence struct {
		HoldTimers *int `json:"hold_timers"`
		ExitCode   *int `json:"exit_code"`
		Receipt    *struct {
			Generation int64  `json:"generation"`
			Outcome    string `json:"outcome"`
		} `json:"receipt"`
	}
	if err := json.Unmarshal(raw, &evidence); err != nil {
		t.Fatal(err)
	}
	if evidence.ExitCode == nil || *evidence.ExitCode != exitCode {
		t.Fatal("native command exit receipt differs", string(raw))
	}
	if evidence.HoldTimers == nil || *evidence.HoldTimers != 0 ||
		evidence.Receipt != nil && (evidence.Receipt.Generation != 0 || evidence.Receipt.Outcome != "") {
		t.Fatal("native command opened a hold", string(raw), string(out))
	}
	t.Logf("native exit %d: %s", exitCode, raw)
	return raw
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

func finalRetryPhase(ctx context.Context, woc *wfOperationCtx, phase core.PodPhase, code int32, message string) {
	setPodPhases(ctx, woc, func(n *wf.NodeStatus) core.PodPhase {
		if n.Fulfilled() {
			return ""
		}
		n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr("")}}}
		woc.wf.Status.Nodes[n.ID] = *n
		woc.wf.Status.MarkTaskResultComplete(ctx, n.ID)
		return phase
	}, func(p *core.Pod, _ *wfOperationCtx) {
		p.Status.Message = message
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
		t.Fatal("second failure was not held", line, err)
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
	if err != nil || len(pods.Items) != 2 || woc.wf.Status.Phase != wf.WorkflowRunning {
		t.Fatal("held final attempt scheduled work", woc.wf.Status.Phase, err)
	}
	for _, args := range [][]string{
		{"exec", "--pod-uid", "uid", "--generation", "1", "--operation-id", "fix", "--timeout-ms", "30000", "--", "sh", "-c", `cat "$1/commands"; touch "$1/fixed"`, "sh", fix},
		{"rerun", "--pod-uid", "uid", "--generation", "1", "--operation-id", "resume"},
	} {
		out, err := finalRetryCommand(t, root, values, args).CombinedOutput()
		if err != nil {
			t.Fatal("native final attempt action failed", args[0], err, string(out))
		}
		if args[0] == "exec" && !bytes.Contains(out, []byte("run\nrun\n")) {
			t.Fatal("exec did not inspect both failures", string(out))
		}
	}
	_, _ = io.Copy(io.Discard, stderr)
	if err = command.Wait(); err != nil {
		t.Fatal("fixed final attempt failed", err)
	}
	finalRetryPhase(ctx, woc, core.PodSucceeded, 0, "")
}
