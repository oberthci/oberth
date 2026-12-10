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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/argoproj/argo-workflows/v4/config"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/argoproj/argo-workflows/v4/workflow/artifacts/s3"
	"github.com/argoproj/argo-workflows/v4/workflow/common"
	"github.com/minio/minio-go/v7/pkg/credentials"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/yaml"
)

func TestOberthCommonShapes(t *testing.T) {
	t.Setenv("INFORMER_WRITE_BACK", "true")
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "credentials"))
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_DEFAULT_PROFILE", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	for _, key := range []string{"AWS_CONTAINER_AUTHORIZATION_TOKEN", "AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_ROLE_ARN", "AWS_ROLE_SESSION_NAME"} {
		t.Setenv(key, "")
	}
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
	raw, err = os.ReadFile(filepath.Join(os.Getenv("OBERTH_SHAPES_CASES"), "executor-config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var installation config.Config
	if err := yaml.UnmarshalStrict(raw, &installation); err != nil || installation.Executor == nil {
		t.Fatal("replay executor configuration missing", err)
	}
	// Resolve the installation's selectors against synthetic Secret data. No
	// credential service, artifact endpoint or host credential file is contacted.
	secret := core.Secret{ObjectMeta: meta.ObjectMeta{Name: "shapes-artifacts"}, Data: map[string][]byte{"accessKey": []byte("shapes-test-access"), "secretKey": []byte("shapes-test-secret")}}
	for _, e := range installation.Executor.Env {
		if e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil || e.ValueFrom.SecretKeyRef.Name != secret.Name || len(secret.Data[e.ValueFrom.SecretKeyRef.Key]) == 0 {
			t.Fatal("replay executor credential selector missing")
		}
		t.Setenv(e.Name, string(secret.Data[e.ValueFrom.SecretKeyRef.Key]))
	}
	if os.Getenv("AWS_ACCESS_KEY_ID") == "" || os.Getenv("AWS_SECRET_ACCESS_KEY") == "" {
		t.Fatal("replay executor credential environment missing")
	}
	commonShapeStorage(t, &w)
	w.Name, w.GenerateName, w.Namespace, w.UID = "shapes", "", "default", "native-shapes"
	sa := defaultServiceAccount.DeepCopy()
	sa.Name = w.Spec.Executor.ServiceAccountName
	ctx := logging.TestContext(t.Context())
	cancel, c := newController(ctx, &w, sa, defaultServiceAccount, func(c *WorkflowController) {
		c.Config.Executor = installation.Executor
		c.eventRecorderManager = &testEventRecorderManager{eventRecorder: record.NewFakeRecorder(10000)}
		for _, image := range []string{"busybox:1.37", "curlimages/curl:8.11.1", "gcr.io/kaniko-project/executor:v1.23.2-debug", "oberth.ci/helper:1"} {
			c.Config.Images[image] = config.Image{Cmd: []string{}}
		}
	})
	defer cancel()
	woc := newWorkflowOperationCtx(ctx, &w, c)
	root := t.TempDir()
	install := commonShapePod(t, ctx, woc, "install")
	commonShapeExecutorCredentials(t, install, installation.Executor.Env)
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
		commonShapeExecutorCredentials(t, pod, installation.Executor.Env)
		work := t.TempDir()
		if err := os.WriteFile(filepath.Join(work, "deps"), deps, 0600); err != nil {
			t.Fatal(err)
		}
		commonShapeInput(t, pod, "deps", woc.wf.Status.Nodes[install.Annotations[common.AnnotationKeyNodeID]].Outputs.Artifacts[0])
		commonShapeShell(t, &w.GetTemplateByName("build").InitContainers[0].Container, work)
		receipt = commonShapeHold(t, ctx, woc, pod, work, shape, attempt, attempt == attempts-1)
	}
	consumer := commonShapePod(t, ctx, woc, "test")
	commonShapeExecutorCredentials(t, consumer, installation.Executor.Env)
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

type commonShapeNoIAMTransport struct{ calls int }

func (r *commonShapeNoIAMTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.calls++
	return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("no IAM service")), Request: req}, nil
}

func commonShapeStorage(t *testing.T, w *wf.Workflow) {
	t.Helper()
	for _, name := range []string{"install", "build"} {
		a := w.GetTemplateByName(name).Outputs.Artifacts[0].S3
		if a == nil || a.AccessKeySecret != nil || a.SecretKeySecret != nil || a.RoleARN != "" {
			t.Fatal("replay storage must use executor credentials")
		}
		creds, err := s3.GetCredentials(logging.TestContext(t.Context()), s3.S3ClientOpts{Endpoint: a.Endpoint, Region: a.Region, RoleARN: a.RoleARN, UseSDKCreds: a.UseSDKCreds})
		if err != nil {
			t.Fatal("replay artifact credential setup failed")
		}
		transport := &commonShapeNoIAMTransport{}
		value, err := creds.GetWithContext(&credentials.CredContext{Client: &http.Client{Transport: transport}, Endpoint: "http://" + a.Endpoint})
		if err != nil || transport.calls != 0 || value.AccessKeyID != os.Getenv("AWS_ACCESS_KEY_ID") || value.SecretAccessKey != os.Getenv("AWS_SECRET_ACCESS_KEY") || value.SignerType != credentials.SignatureV4 {
			t.Fatal("replay artifact authentication did not resolve executor credentials", name, "IAM requests", transport.calls)
		}
	}
}

func commonShapeExecutorCredentials(t *testing.T, pod core.Pod, expected []core.EnvVar) {
	t.Helper()
	for _, c := range append(slices.Clone(pod.Spec.Containers), pod.Spec.InitContainers...) {
		for _, e := range expected {
			i := slices.IndexFunc(c.Env, func(v core.EnvVar) bool { return v.Name == e.Name })
			if c.Name == "init" || c.Name == "wait" {
				if i < 0 || !reflect.DeepEqual(c.Env[i], e) {
					t.Fatal("executor lost replay credential selector", c.Name, e.Name)
				}
			} else if i >= 0 {
				t.Fatal("executor credential leaked into authored container", c.Name, e.Name)
			}
		}
	}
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

func commonShapeHold(t *testing.T, ctx context.Context, woc *wfOperationCtx, pod core.Pod, work, shape string, attempt int, final bool) []byte {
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
		raw, err := os.ReadFile(filepath.Join(os.Getenv("OBERTH_SHAPES_CASES"), shape+"-service.json"))
		if err != nil {
			t.Fatal(err)
		}
		var services []wf.UserContainer
		if err := json.Unmarshal(raw, &services); err != nil || len(services) != 1 {
			t.Fatal("authored service oracle missing", err)
		}
		authored := services[0]
		// Argo adds its emissary prefix to every authored container.
		command := native.Command[slices.Index(native.Command, "--")+1:]
		if native.Image != authored.Image || !slices.Equal(command, authored.Command) || !slices.Equal(native.Args, authored.Args) {
			t.Fatal("service sidecar changed", native)
		}
		// The HTTP server is a host stand-in; the independent authored oracle
		// above checks preservation without claiming to run the sidecar image.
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
	if shape == "retry" && (values["OBERTH_HOLD_ATTEMPT"] != strconv.Itoa(attempt) || values["OBERTH_HOLD_LIMIT"] != "2") {
		t.Fatal("native controller did not resolve retry declaration", attempt)
	}
	// Unix sockets have a short pathname limit on macOS.
	root, err := os.MkdirTemp("", "shape-hold-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	command := finalRetryCommand(t, root, values, argv)
	if !final {
		command.Env = append(command.Env, "OBERTH_FINAL_RETRY_EARLY=1", "OBERTH_SHAPES_EARLY_EVIDENCE=1")
		raw, err := command.CombinedOutput()
		if err == nil || command.ProcessState.ExitCode() != 7 {
			t.Fatal("early retry did not fail natively", err, string(raw))
		}
		raw, err = os.ReadFile(filepath.Join(root, "early-evidence.json"))
		if err != nil {
			t.Fatal("early retry evidence missing", err)
		}
		var evidence struct {
			HoldTimers *int `json:"hold_timers"`
			ExitCode   *int `json:"exit_code"`
			Receipt    *struct {
				Generation int64  `json:"generation"`
				Outcome    string `json:"outcome"`
			} `json:"receipt"`
		}
		t.Logf("early retry %d durable evidence: %s", attempt, raw)
		if err := json.Unmarshal(raw, &evidence); err != nil {
			t.Fatal("invalid early retry evidence", err)
		}
		if evidence.HoldTimers == nil || *evidence.HoldTimers != 0 || evidence.ExitCode == nil || *evidence.ExitCode != 7 {
			t.Fatal("early retry entered hold", string(raw))
		}
		if receipt := evidence.Receipt; receipt != nil && (receipt.Generation != 0 || receipt.Outcome != "") {
			t.Fatal("early retry retained a hold receipt", string(raw))
		}
		if err := os.WriteFile(filepath.Join(os.Getenv("OBERTH_SHAPES_CASES"), "retry-early-"+strconv.Itoa(attempt)+".json"), raw, 0600); err != nil {
			t.Fatal(err)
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
