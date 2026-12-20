package argojob

import (
	"context"
	"encoding/json"
	"fmt"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"io"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	kclock "k8s.io/utils/clock"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestErrorOnlyRetriesDiscoverEveryFailedAttempt(t *testing.T) {
	t.Parallel()
	for _, policy := range []wf.RetryPolicy{wf.RetryPolicyOnError} {
		leaf := wf.Template{Name: "build", Container: &core.Container{Command: []string{"bash", "-c"}}, RetryStrategy: &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: policy, Backoff: &wf.Backoff{Duration: "30s", Factor: new(intstr.FromInt(2))}}}
		p := nativebinding.Preparation{Assist: true, HelperImage: "oberth.ci/helper:1"}
		if err := armHold(t.Context(), nativeLeaf{workflow: &wf.Workflow{}, template: &leaf}, p, admissioncontract.PlanEntry{HoldEligible: true}); err != nil {
			t.Fatal(err)
		}
		w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{leaf}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{}}}
		w.Name = "run"
		retry := wf.NodeStatus{ID: "retry", Name: "run.build", Type: wf.NodeTypeRetry, Children: []string{"zero", "one", "two"}}
		w.Status.Nodes[retry.ID] = retry
		for i, id := range retry.Children {
			n := wf.NodeStatus{ID: id, Name: retry.Name + "(" + string(rune('0'+i)) + ")", Type: wf.NodeTypePod, TemplateName: "build"}
			w.Status.Nodes[id] = n
			if !holdArmed(w, n) {
				t.Fatal("failed exit not discoverable on its current error retry", policy, i)
			}
		}
		// Discovery must reject a stale last-attempt configuration.
		for i := range leaf.Container.Env {
			if leaf.Container.Env[i].Name == "OBERTH_HOLD_LIMIT" {
				leaf.Container.Env[i].Value = "2"
			}
		}
		w.Spec.Templates[0] = leaf
		if holdArmed(w, w.Status.Nodes["two"]) {
			t.Fatal("last-attempt gate accepted")
		}
	}
}

func TestBAllTemplateUsesMustBeEligible(t *testing.T) {
	t.Parallel()
	for _, entries := range [][]admissioncontract.PlanEntry{
		{{Template: "build", HoldEligible: true}, {Template: "build", HoldEligible: false}},
		{{Template: "build", HoldEligible: false}, {Template: "build", HoldEligible: true}},
	} {
		folded, known := planTemplate(admissioncontract.Plan{Entries: entries}, "build")
		if !known || folded.HoldEligible {
			t.Fatal("one use bypassed another", folded)
		}
	}
	if unknown, known := planTemplate(admissioncontract.Plan{}, "unknown"); known || unknown.HoldEligible {
		t.Fatal("unknown template eligible")
	}
}
func TestBCanonicalUIDAndScriptArguments(t *testing.T) {
	t.Parallel()
	main := core.Container{Command: []string{"sh", "-e"}, Args: []string{"authored"}, Env: []core.EnvVar{{Name: "OBERTH_HOLD_POD_UID", Value: "foreign"}, {Name: "OBERTH_HOLD_POD_UID", Value: "foreign2"}}}
	leaf := wf.Template{Script: &wf.ScriptTemplate{Container: main, Source: "exit 7"}}
	p := nativebinding.Preparation{Assist: true, HelperImage: "oberth.ci/helper:1"}
	if err := armHold(t.Context(), nativeLeaf{workflow: &wf.Workflow{}, template: &leaf}, p, admissioncontract.PlanEntry{HoldEligible: true}); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range leaf.Script.Env {
		if e.Name == "OBERTH_HOLD_POD_UID" {
			count++
			if e.Value != "" || e.ValueFrom == nil || e.ValueFrom.FieldRef.FieldPath != "metadata.uid" {
				t.Fatal(e)
			}
		}
	}
	if count != 1 || !slices.Equal(leaf.Script.Args, main.Args) || !slices.Equal(leaf.Script.Command, []string{holdBinary, "run", "--", "sh", "-e"}) {
		t.Fatal(leaf.Script)
	}
}

func TestBArmingConfigurationBounds(t *testing.T) {
	t.Parallel()
	for _, ttl := range []time.Duration{-time.Second, time.Nanosecond, 4*time.Hour + time.Second} {
		leaf := wf.Template{Container: &core.Container{Command: []string{"true"}}}
		if armHold(t.Context(), nativeLeaf{workflow: &wf.Workflow{}, template: &leaf}, nativebinding.Preparation{Assist: true, HoldTTL: ttl, HelperImage: "oberth.ci/helper:1"}, admissioncontract.PlanEntry{HoldEligible: true}) == nil {
			t.Fatal("invalid helper TTL accepted", ttl)
		}
	}
}

func TestErrorRetryWrapperHoldsFirstFailedExit(t *testing.T) {
	for _, policy := range []wf.RetryPolicy{wf.RetryPolicyOnError} {
		leaf := wf.Template{Container: &core.Container{Command: []string{"sh", "-c"}}, RetryStrategy: &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: policy}}
		if err := armHold(t.Context(), nativeLeaf{workflow: &wf.Workflow{}, template: &leaf}, nativebinding.Preparation{Assist: true, HelperImage: "oberth.ci/helper:1"}, admissioncontract.PlanEntry{HoldEligible: true}); err != nil {
			t.Fatal(err)
		}
		r, clock := testHoldRuntime(t)
		env := map[string]string{"OBERTH_HOLD_POD_UID": "uid"}
		for _, value := range leaf.Container.Env {
			if value.ValueFrom == nil {
				env[value.Name] = value.Value
			}
		}
		r.env = func(key string) string { return env[key] }
		held := false
		r.after = func(d time.Duration) <-chan time.Time {
			held = true
			clock.advance(d)
			timer := make(chan time.Time, 1)
			timer <- r.now()
			return timer
		}
		code := r.dispatch(t.Context(), []string{"run", "--", "sh", "-c", "exit 7"}, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: io.Discard})
		if code != 7 || !held {
			t.Fatal("first failed exit bypassed hold", policy, code, held)
		}
	}
}

func TestFinalRetryWrapper(t *testing.T) {
	for _, policy := range []wf.RetryPolicy{wf.RetryPolicyOnFailure, wf.RetryPolicyAlways} {
		leaf := wf.Template{Container: &core.Container{Command: []string{"sh", "-c"}}, RetryStrategy: &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: policy}}
		if err := armHold(t.Context(), nativeLeaf{workflow: &wf.Workflow{}, template: &leaf}, nativebinding.Preparation{Assist: true, HelperImage: "helper"}, admissioncontract.PlanEntry{HoldEligible: true}); err != nil {
			t.Fatal(err)
		}
		for attempt := 0; attempt <= 3; attempt++ {
			r, clock := testHoldRuntime(t)
			values := map[string]string{"OBERTH_HOLD_POD_UID": "uid"}
			for _, v := range leaf.Container.Env {
				if v.ValueFrom == nil {
					values[v.Name] = strings.ReplaceAll(v.Value, "{{retries}}", strconv.Itoa(attempt))
				}
			}
			r.env = func(key string) string { return values[key] }
			held := false
			r.after = func(d time.Duration) <-chan time.Time {
				held = true
				clock.advance(d)
				ch := make(chan time.Time, 1)
				ch <- r.now()
				return ch
			}
			if code := r.dispatch(t.Context(), []string{"run", "--", "sh", "-c", "exit 7"}, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: io.Discard}); code != 7 || held != (attempt == 2) {
				t.Fatal("hold did not use only the native final attempt", policy, attempt, code, held)
			}
		}
	}
}

func TestFinalRetryDeclarationCallers(t *testing.T) {
	for _, policy := range []wf.RetryPolicy{wf.RetryPolicyOnFailure, wf.RetryPolicyOnTransientError} {
		t.Run(string(policy), func(t *testing.T) {
			checkFinalRetryDeclarationCallers(t, policy)
		})
	}
}

func checkFinalRetryDeclarationCallers(t *testing.T, policy wf.RetryPolicy) {
	t.Helper()
	leaf := wf.Template{Name: "build", Container: &core.Container{Command: []string{"sh", "-c"}}, RetryStrategy: &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: policy}}
	if err := wrapHold(t.Context(), nativeLeaf{template: &leaf}, nativebinding.Preparation{HelperImage: "helper"}); err != nil {
		t.Fatal(err)
	}
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run", Namespace: "ci", UID: "workflow"}, Spec: wf.WorkflowSpec{Templates: []wf.Template{leaf}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{}}}
	w.Status.Nodes["retry"] = wf.NodeStatus{ID: "retry", Name: "run.build", Type: wf.NodeTypeRetry, Children: []string{"zero", "one", "two"}}
	e := &Executor{config: Config{Pods: &unrecordedLogPods{}}}
	for i, id := range []string{"zero", "one", "two"} {
		n := wf.NodeStatus{ID: id, Name: fmt.Sprintf("run.build(%d)", i), TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodeRunning}
		w.Status.Nodes[id] = n
		p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: id, Namespace: "ci", UID: types.UID(id), Labels: map[string]string{"workflows.argoproj.io/workflow": w.Name}, Annotations: map[string]string{"workflows.argoproj.io/node-id": id, "workflows.argoproj.io/node-name": n.Name}, OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}}, Status: core.PodStatus{Phase: core.PodRunning, ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}}}
		checkFinalRetryLiveBindings(t, w, n, p)
		n.Phase = wf.NodeFailed
		n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(`{"pod_uid":"` + id + `","cpu":{"cpu_seconds":0.8,"wall_seconds":10}}`)}}}
		w.Status.Nodes[id] = n
		tr := &tracking{terminalHoldChecks: map[string]terminalHoldCheck{}}
		if wrapperCPUResult(w, n) == nil || len(terminalHoldNodes(tr, w, nil)) != i+1 || e.terminalHoldsChecked(tr, w, nil) {
			t.Fatal("early native exit lost CPU or terminal evidence", i)
		}
		for _, ended := range terminalHoldNodes(tr, w, nil) {
			tr.terminalHoldChecks[terminalHoldIdentity(ended)] = terminalHoldCheck{}
		}
		if !e.terminalHoldsChecked(tr, w, nil) {
			t.Fatal("checked native attempts remained pending")
		}
	}
	for _, env := range []core.EnvVar{{Name: "OBERTH_HOLD_ATTEMPT", Value: "0"}, {Name: "OBERTH_HOLD_LIMIT", Value: "0"}, {Name: "OBERTH_HOLD_LIMIT", Value: "3"}, {Name: "OBERTH_HOLD_ATTEMPT", Value: "{{retries}}", ValueFrom: &core.EnvVarSource{FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.name"}}}} {
		changed := w.DeepCopy()
		changed.Spec.Templates[0].Container.Env = canonicalHoldEnv(changed.Spec.Templates[0].Container.Env, env)
		if holdArmed(changed, changed.Status.Nodes["two"]) {
			t.Fatal("changed attempt declaration accepted", env)
		}
	}
}

// The native controller oracle executes the helper against its resolved Pod env.
// This host fixture has no container PID namespace; the regular runtime tests
// separately cover process quiescence and the authenticated server peer.
func TestFinalRetryProcessEntry(t *testing.T) {
	if os.Getenv("OBERTH_FINAL_RETRY_PROCESS") != "1" {
		return
	}
	clock := newHoldTestClock()
	if os.Getenv("OBERTH_FINAL_RETRY_CLOCK") == "stale" {
		clock.advance(-time.Hour)
	}
	root := os.Getenv("OBERTH_FINAL_RETRY_ROOT")
	r := holdRuntime{root: root, socket: filepath.Join(root, "hold.sock"), listen: listenTestHoldSocket, start: startInspection, env: os.Getenv, now: kclock.RealClock{}.Now, after: clock.After, signals: make(chan os.Signal, 8), rerunPeer: func(net.Conn) bool { return true }}
	holdTimers := 0
	if os.Getenv("OBERTH_FINAL_RETRY_EARLY") == "1" {
		r.now = clock.Now
		r.after = func(d time.Duration) <-chan time.Time {
			holdTimers++
			clock.advance(d)
			ch := make(chan time.Time, 1)
			ch <- r.now()
			return ch
		}
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("OBERTH_FINAL_RETRY_ARGS")), &args); err != nil {
		t.Fatal(err)
	}
	code := r.dispatch(context.Background(), args, HoldIO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr})
	if os.Getenv("OBERTH_SHAPES_EARLY_EVIDENCE") == "1" {
		receipt, err := os.ReadFile(filepath.Join(root, "result.json"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		body, err := json.Marshal(struct {
			HoldTimers int             `json:"hold_timers"`
			ExitCode   int             `json:"exit_code"`
			Receipt    json.RawMessage `json:"receipt,omitempty"`
		}{holdTimers, code, receipt})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "early-evidence.json"), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	os.Exit(code)
}

func checkFinalRetryLiveBindings(t *testing.T, w *wf.Workflow, n wf.NodeStatus, p *core.Pod) {
	t.Helper()

	h := model.LiveHold{HeldNotice: model.HeldNotice{NodeID: n.ID, PodUID: string(p.UID), Step: "build"}, PodName: p.Name}
	if !holdArmed(w, n) || len(holdCandidates(w, []*core.Pod{p}, "run")) != 1 || !holdBindingMatches(w, n, p, h) || !inPodAttemptMatches(w, p, h) {
		t.Fatal("declared wrapper lost a caller's native binding", n.ID)
	}
	p.UID = "foreign"
	if holdBindingMatches(w, n, p, h) || inPodAttemptMatches(w, nil, h) {
		t.Fatal("declaration bypassed physical Pod binding")
	}
}
