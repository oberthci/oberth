package controller

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/argoproj/argo-workflows/v4/config"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/argoproj/argo-workflows/v4/workflow/common"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
)

func TestOberthCommonShapes(t *testing.T) {
	t.Setenv("INFORMER_WRITE_BACK", "true")
	for _, shape := range []string{"sidecar", "container-build", "artifact-chain", "retry"} {
		t.Run(shape, func(t *testing.T) { commonShape(t, shape) })
	}
}

func commonShape(t *testing.T, shape string) {
	raw, err := os.ReadFile(filepath.Join(os.Getenv("OBERTH_SHAPES_CASES"), shape+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var w wf.Workflow
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	w.Name, w.GenerateName, w.Namespace, w.UID = "shapes", "", "default", "native-shapes"
	sa := defaultServiceAccount.DeepCopy()
	sa.Name = w.Spec.Executor.ServiceAccountName
	ctx := logging.TestContext(t.Context())
	cancel, c := newController(ctx, &w, sa, defaultServiceAccount, func(c *WorkflowController) {
		c.eventRecorderManager = &testEventRecorderManager{eventRecorder: record.NewFakeRecorder(10000)}
		for _, image := range []string{"busybox:1.37", "curlimages/curl:8.11.1", "gcr.io/kaniko-project/executor:v1.23.2-debug", "oberth.ci/helper:1"} {
			c.Config.Images[image] = config.Image{Cmd: []string{}}
		}
	})
	defer cancel()
	woc := newWorkflowOperationCtx(ctx, &w, c)
	root := t.TempDir()
	install := commonShapePod(t, ctx, woc, "install")
	commonShapeShell(t, w.GetTemplateByName("install").Container, root)
	deps, err := os.ReadFile(filepath.Join(root, "deps"))
	if err != nil || string(deps) != "dependencies" {
		t.Fatal("producer bytes", string(deps), err)
	}
	commonShapeComplete(t, ctx, woc, install, 0, "")
	attempts := 1
	if shape == "retry" {
		attempts = 3
	}
	var receipt []byte
	for attempt := range attempts {
		task := "build"
		if shape == "retry" {
			task += "(" + string(rune('0'+attempt)) + ")"
		}
		pod := commonShapePod(t, ctx, woc, task)
		work := t.TempDir()
		if err := os.WriteFile(filepath.Join(work, "deps"), deps, 0600); err != nil {
			t.Fatal(err)
		}
		commonShapeInput(t, pod, "deps", woc.wf.Status.Nodes[install.Annotations[common.AnnotationKeyNodeID]].Outputs.Artifacts[0])
		commonShapeShell(t, &w.GetTemplateByName("build").InitContainers[0].Container, work)
		receipt = commonShapeHold(t, ctx, woc, pod, work, shape, attempt == attempts-1)
	}
	consumer := commonShapePod(t, ctx, woc, "test")
	var output wf.Artifact
	for _, n := range woc.wf.Status.Nodes {
		if n.Type == wf.NodeTypePod && n.Phase == wf.NodeSucceeded && strings.Contains(n.Name, ".build") {
			output = n.Outputs.Artifacts[0]
		}
	}
	commonShapeInput(t, consumer, "result", output)
	// The fake artifact transport copies the bytes produced by the real helper command.
	// Controller resolution of the producer's location is checked separately above.
	result, err := os.ReadFile(filepath.Join(os.Getenv("OBERTH_SHAPES_CASES"), shape+"-artifact"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "result"), result, 0600); err != nil {
		t.Fatal(err)
	}
	commonShapeShell(t, w.GetTemplateByName("test").Container, root)
	commonShapeComplete(t, ctx, woc, consumer, 0, "")
	for range 10 {
		woc.operate(ctx)
		if woc.wf.Status.Phase.Completed() {
			break
		}
	}
	pods, err := c.kubeclientset.CoreV1().Pods(w.Namespace).List(ctx, meta.ListOptions{})
	if err != nil || len(pods.Items) != attempts+2 || woc.wf.Status.Phase != wf.WorkflowSucceeded {
		t.Fatal("wrong native completion", woc.wf.Status, len(pods.Items), err)
	}
	raw, err = json.Marshal(struct {
		Workflow *wf.Workflow
		Receipt  json.RawMessage
	}{woc.wf, receipt})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("OBERTH_SHAPES_CASES"), shape+"-result.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Log("held failure; exec patch; one explicit resume; same Pod passed; downstream consumed output")
}

func commonShapePod(t *testing.T, ctx context.Context, woc *wfOperationCtx, task string) core.Pod {
	t.Helper()
	for range 10 {
		woc.operate(ctx)
		pods, err := woc.controller.kubeclientset.CoreV1().Pods(woc.wf.Namespace).List(ctx, meta.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pods.Items {
			if p.Annotations[common.AnnotationKeyNodeName] == woc.wf.Name+"."+task {
				return p
			}
		}
	}
	t.Fatal("native controller did not create task", task, woc.wf.Status)
	return core.Pod{}
}

func commonShapeComplete(t *testing.T, ctx context.Context, woc *wfOperationCtx, pod core.Pod, code int32, receipt string) {
	t.Helper()
	id := pod.Annotations[common.AnnotationKeyNodeID]
	setPodPhases(ctx, woc, func(n *wf.NodeStatus) core.PodPhase {
		if n.ID != id {
			return ""
		}
		leaf := woc.wf.GetTemplateByName(n.TemplateName)
		n.Outputs = leaf.Outputs.DeepCopy()
		for i := range n.Outputs.Parameters {
			n.Outputs.Parameters[i].ValueFrom = nil
			n.Outputs.Parameters[i].Value = wf.AnyStringPtr(receipt)
		}
		for i := range n.Outputs.Artifacts {
			n.Outputs.Artifacts[i].S3.Key = strings.ReplaceAll(n.Outputs.Artifacts[i].S3.Key, "{{workflow.uid}}", string(woc.wf.UID))
		}
		woc.wf.Status.Nodes[n.ID] = *n
		woc.wf.Status.MarkTaskResultComplete(ctx, n.ID)
		if code == 0 {
			return core.PodSucceeded
		}
		return core.PodFailed
	}, func(p *core.Pod, _ *wfOperationCtx) {
		p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: code}}}, {Name: "wait", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}}}
	})
}

func commonShapeInput(t *testing.T, pod core.Pod, name string, output wf.Artifact) {
	t.Helper()
	for _, c := range append(slices.Clone(pod.Spec.Containers), pod.Spec.InitContainers...) {
		for _, e := range c.Env {
			if e.Name != "ARGO_TEMPLATE" {
				continue
			}
			var leaf wf.Template
			if err := json.Unmarshal([]byte(e.Value), &leaf); err != nil {
				t.Fatal(err)
			}
			for _, input := range leaf.Inputs.Artifacts {
				if input.Name == name && input.S3 != nil && output.S3 != nil && reflect.DeepEqual(input.S3, output.S3) {
					return
				}
			}
		}
	}
	t.Fatal("native artifact input did not resolve to producer output", name, output)
}

func commonShapeShell(t *testing.T, main *core.Container, work string) {
	t.Helper()
	argv := append(slices.Clone(main.Command), main.Args...)
	if i := slices.Index(argv, "/oberth-hold/bin/oberth-hold"); i >= 0 {
		argv = argv[i+3:]
	}
	replacer := strings.NewReplacer("/work", work, "/tmp", work, "/inputs", work)
	for i := range argv {
		argv[i] = replacer.Replace(argv[i])
	}
	cmd := exec.CommandContext(t.Context(), argv[0], argv[1:]...)
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatal("authored fixture command", err, string(raw))
	}
}

func commonShapeHold(t *testing.T, ctx context.Context, woc *wfOperationCtx, pod core.Pod, work, shape string, final bool) []byte {
	t.Helper()
	main := pod.Spec.Containers[slices.IndexFunc(pod.Spec.Containers, func(c core.Container) bool { return c.Name == "main" })]
	index := slices.Index(main.Command, "/oberth-hold/bin/oberth-hold")
	if index < 0 {
		t.Fatal("held shape has no native wrapper", main.Command)
	}
	checkHoldStorage(t, pod, woc.wf)
	argv := append(slices.Clone(main.Command[index+1:]), main.Args...)
	service := ""
	var requests atomic.Int32
	if shape == "sidecar" {
		side := slices.IndexFunc(pod.Spec.Containers, func(c core.Container) bool { return c.Name == "service" })
		if side < 0 {
			t.Fatal("service sidecar missing")
		}
		native := pod.Spec.Containers[side]
		authored := woc.wf.GetTemplateByName("build").Sidecars[0]
		// Argo adds its emissary prefix to every authored container.
		command := native.Command[slices.Index(native.Command, "--")+1:]
		if native.Image != authored.Image || !slices.Equal(command, authored.Command) || !slices.Equal(native.Args, authored.Args) {
			t.Fatal("service sidecar changed", native)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { requests.Add(1); _, _ = io.WriteString(w, "serving") }))
		defer server.Close()
		service = server.URL
	}
	if shape == "container-build" {
		if main.Image != "gcr.io/kaniko-project/executor:v1.23.2-debug" || !slices.Equal(argv, []string{"run", "--", "/kaniko/executor", "--context=dir:///work", "--dockerfile=/work/Dockerfile", "--destination=shapes:test", "--no-push", "--tar-path=/work/result"}) {
			t.Fatal("builder invocation changed", argv)
		}
		// The host has no container runtime. This builder stand-in validates the
		// planted Dockerfile error and emits a tar consumed by the scan step.
		argv = []string{"run", "--", "sh", "-ec", `! grep -q BROKEN /work/Dockerfile || exit 7; printf '[]' > /work/manifest.json; tar cf /work/result -C /work manifest.json`}
	}
	for i := range argv {
		argv[i] = strings.ReplaceAll(argv[i], "/work", work)
		argv[i] = strings.ReplaceAll(argv[i], "/inputs/", work+"/")
		if service != "" {
			argv[i] = strings.ReplaceAll(argv[i], "http://127.0.0.1:8080", service)
		}
	}
	values := map[string]string{}
	for _, e := range main.Env {
		if e.ValueFrom == nil {
			values[e.Name] = strings.ReplaceAll(e.Value, "/inputs/", work+"/")
		}
	}
	// Unix sockets have a short pathname limit on macOS.
	root, err := os.MkdirTemp("", "shape-hold-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	command := finalRetryCommand(t, root, values, argv)
	if !final {
		command.Env = append(command.Env, "OBERTH_FINAL_RETRY_EARLY=1")
		raw, err := command.CombinedOutput()
		if err == nil || command.ProcessState.ExitCode() != 7 || strings.Contains(string(raw), "held for a fix") {
			t.Fatal("early retry held", err, string(raw))
		}
		commonShapeComplete(t, ctx, woc, pod, 7, "")
		return nil
	}
	stderr, err := command.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	line, err := bufio.NewReader(stderr).ReadString('\n')
	if err != nil || !strings.Contains(line, "command exited 7; held for a fix") {
		t.Fatal("failing shape not held", line, err)
	}
	setPodPhases(ctx, woc, func(n *wf.NodeStatus) core.PodPhase {
		if n.ID == pod.Annotations[common.AnnotationKeyNodeID] {
			return core.PodRunning
		}
		return ""
	}, func(p *core.Pod, _ *wfOperationCtx) {
		p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}
	})
	for range 3 {
		woc.operate(ctx)
	}
	pods, err := woc.controller.kubeclientset.CoreV1().Pods(pod.Namespace).List(ctx, meta.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pods.Items {
		if strings.HasSuffix(p.Annotations[common.AnnotationKeyNodeName], ".test") {
			t.Fatal("consumer started during hold")
		}
	}
	if woc.wf.Status.Nodes[pod.Annotations[common.AnnotationKeyNodeID]].Outputs != nil {
		t.Fatal("native outputs published during hold")
	}
	if _, err := os.Stat(filepath.Join(work, "result")); !os.IsNotExist(err) {
		t.Fatal("failed command published output bytes", err)
	}
	patch := `printf fixed > "$1/defect"`
	if shape == "container-build" {
		patch = `printf 'FROM scratch\n' > "$1/Dockerfile"`
	}
	for _, args := range [][]string{
		{"exec", "--pod-uid", "uid", "--generation", "1", "--operation-id", "patch", "--timeout-ms", "10000", "--", "sh", "-ec", patch, "sh", work},
		{"rerun", "--pod-uid", "uid", "--generation", "1", "--operation-id", "cycle-1"},
	} {
		if raw, err := finalRetryCommand(t, root, values, args).CombinedOutput(); err != nil {
			t.Fatal("held action", args[0], err, string(raw))
		}
	}
	_, _ = io.Copy(io.Discard, stderr)
	if err := command.Wait(); err != nil {
		t.Fatal("patched shape failed", err)
	}
	if shape == "sidecar" && requests.Load() != 2 {
		t.Fatal("sidecar did not serve both failure and resume", requests.Load())
	}
	raw, err := os.ReadFile(filepath.Join(root, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := os.ReadFile(filepath.Join(work, "result"))
	if err != nil {
		t.Fatal(err)
	}
	// Store the actual bytes for the downstream host command after native resolution.
	if err := os.WriteFile(filepath.Join(os.Getenv("OBERTH_SHAPES_CASES"), shape+"-artifact"), result, 0600); err != nil {
		t.Fatal(err)
	}
	commonShapeComplete(t, ctx, woc, pod, 0, string(raw))
	return raw
}
