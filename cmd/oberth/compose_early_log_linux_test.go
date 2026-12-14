//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestComposedEarlyLogStreamsBeforeNextAppend(t *testing.T) {
	for _, whole := range []bool{false, true} {
		t.Run(map[bool]string{false: "named", true: "whole two steps"}[whole], func(t *testing.T) { checkComposedEarlyLog(t, whole) })
	}
}

//nolint:contextcheck // Server lifecycle is independent of client request deadlines.
func checkComposedEarlyLog(t *testing.T, whole bool) {
	f := composeFixture(t, composeBinary(t))
	text := &atomic.Pointer[string]{}
	text.Store(new("build part 1\n"))
	native := f.deps.constructors.NativeNew
	f.deps.constructors.NativeNew = func(ctx context.Context, c *composition) (Part, error) {
		c.owners.cluster.Kube = cursorLogCluster{Interface: f.kube, text: text}
		return native(ctx, c)
	}
	document := strings.Replace(composedWorkflow, "entrypoint: build", "entrypoint: pipeline", 1)
	document = strings.Replace(document, "  templates:\n", "  templates:\n  - name: pipeline\n    dag:\n      tasks:\n      - {name: build, template: build}\n      - {name: test, template: build, dependencies: [build]}\n", 1)
	f.git.Write(t, ".oberth/build.yaml", []byte(document))
	f.git.CommitFile(t, "pipeline")
	f.git.Git(t, f.git.Work, "push", f.git.Bare, "HEAD:refs/heads/main")
	f.prepareAdministrator(t)
	_, done := f.run(t)
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	if output, err := f.pushResult(t, "refs/heads/early-output", "-o", "oberth.run=1"); err != nil {
		t.Fatal(output, err)
	}
	run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
	f.deliverSource(t, run)
	live := earlyLogRun{f: f, run: run}
	live.nativeStep(t, 0, false)
	live.waitStep(t, 0, stepmodel.StepRunning)
	app, out, diagnostic := f.revokeApplication(t)
	stale, requested := queueFirstStepSnapshot(t, &app)
	follower := &earlyLogFollower{
		earlyLogRun: live, whole: whole, text: text, out: out,
		requested: requested, poll: cursorLogPoll(t), part: 1,
	}
	app.config.Wait = func(_ context.Context, delay time.Duration) error {
		return follower.wait(t, delay)
	}
	args := []string{"log", run.ID}
	if !whole {
		args = append(args, "build")
	}
	checkCursorLogEnd(t, app.run(t.Context(), args), diagnostic.String())
	want := 1
	if whole {
		want = 2
	}
	if len(stale) != want || follower.waits < want*3+want-1 {
		t.Fatal("did not follow each queued snapshot live", stale, follower.waits, out.String())
	}
	for i := 0; i < want; i++ {
		for p := 1; p <= 3; p++ {
			requireCursorLogLine(t, out.String(), fmt.Sprintf("%s part %d\n", run.Admission.Plan.Entries[i].Name, p))
		}
	}
	if strings.Contains(out.String(), "Step has not started") || strings.Contains(out.String(), "Live log is unavailable") {
		t.Fatal(out.String())
	}
}

type earlyLogRun struct {
	f   *composedFixture
	run stateport.Run
}

type earlyLogFollower struct {
	earlyLogRun
	whole                bool
	text                 *atomic.Pointer[string]
	out                  *bytes.Buffer
	requested            map[string]bool
	poll                 func(string, *bytes.Buffer) error
	step, part, waits    int
	firstFinished, ended bool
}

func (s *earlyLogFollower) wait(t *testing.T, delay time.Duration) error {
	t.Helper()
	if delay != time.Second {
		t.Fatal("log poll delay", delay)
	}
	if s.ended {
		// The capture can commit after the terminal status, so more polls are right.
		return s.poll("the end of the log after the run passed", s.out)
	}
	if s.whole && s.firstFinished && s.step == 0 {
		if !s.requested[s.run.Admission.Plan.Entries[1].Path] {
			return s.poll("the first read of the second step", s.out)
		}
		s.waits++
		s.step, s.part = 1, 1
		s.text.Store(new("test part 1\n"))
		s.nativeStep(t, s.step, false)
		s.waitStep(t, s.step, stepmodel.StepRunning)
		return nil
	}
	name := s.run.Admission.Plan.Entries[s.step].Name
	if !cursorLogLineShown(t, s.out.String(), fmt.Sprintf("%s part %d\n", name, s.part)) {
		return s.poll(fmt.Sprintf("%s part %d", name, s.part), s.out)
	}
	s.waits++
	if s.part < 3 {
		s.part++
		s.text.Store(new(*s.text.Load() + fmt.Sprintf("%s part %d\n", name, s.part)))
		return nil
	}
	s.nativeStep(t, s.step, true)
	s.waitStep(t, s.step, stepmodel.StepPassed)
	s.firstFinished, s.ended = true, !s.whole || s.step == 1
	return nil
}

// Preserve a queued first snapshot on the wire while the composed server already
// has the running projection and live log source. Once that step is read,
// subsequent status reads are untouched.
func queueFirstStepSnapshot(t *testing.T, app *application) (map[string]bool, map[string]bool) {
	t.Helper()
	seen := map[string]bool{}
	requested := map[string]bool{}
	started := map[string]bool{}
	original := app.config.Transport
	app.config.Transport = testTransport(func(q *http.Request) (*http.Response, error) {
		call, err := readEarlyLogCall(q)
		if err != nil {
			return nil, err
		}
		if call.Params.Name == "run_logs" {
			requested[call.Params.Arguments.Step] = true
		}
		response, err := original.RoundTrip(q)
		if err != nil {
			return response, err
		}
		data, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil {
			return nil, err
		}
		observeEarlyLogStart(call, data, started)
		data = queueEarlyLogRecord(t, data, seen, started)
		response.Body = io.NopCloser(bytes.NewReader(data))
		response.ContentLength = int64(len(data))
		return response, nil
	})
	return seen, requested
}

type earlyLogCall struct {
	Params struct {
		Name      string
		Arguments apicontract.RunLogsArgs
	}
}

func readEarlyLogCall(q *http.Request) (earlyLogCall, error) {
	var call earlyLogCall
	if q.Body != nil {
		body, err := io.ReadAll(q.Body)
		if err != nil {
			return call, err
		}
		q.Body = io.NopCloser(bytes.NewReader(body))
		if err := json.Unmarshal(body, &call); err != nil {
			return call, err
		}
	}
	return call, nil
}

func observeEarlyLogStart(call earlyLogCall, data []byte, started map[string]bool) {
	if call.Params.Name == "run_logs" {
		payload, refused, _, err := apicontract.ToolPayload(data)
		var logs apicontract.LogResult
		if err == nil && !refused && json.Unmarshal(payload, &logs) == nil && logs.Meta.Follow {
			started[call.Params.Arguments.Step] = true
		}
	}
}

func queueEarlyLogRecord(t *testing.T, data []byte, seen, started map[string]bool) []byte {
	t.Helper()
	var envelope struct {
		JSONRPC string                     `json:"jsonrpc"`
		ID      json.RawMessage            `json:"id"`
		Result  map[string]json.RawMessage `json:"result"`
	}
	if json.Unmarshal(data, &envelope) == nil {
		var record apicontract.RunRecord
		if json.Unmarshal(envelope.Result["structuredContent"], &record) == nil && len(record.Steps) > 0 {
			changed := queueEarlyLogSteps(&record, seen, started)
			if changed {
				payload, err := json.Marshal(record)
				if err != nil {
					t.Fatal(err)
				}
				envelope.Result["structuredContent"] = payload
				data, err = json.Marshal(envelope)
				if err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	return data
}

func queueEarlyLogSteps(record *apicontract.RunRecord, seen, started map[string]bool) bool {
	changed := false
	for i, step := range record.Steps {
		if step.Status == stepmodel.StepRunning && !started[step.Path] {
			seen[step.Path], changed = true, true
			record.Steps[i].Status, record.Steps[i].DisplayReason = stepmodel.StepQueued, "starting containers"
		}
	}
	return changed
}

func (r earlyLogRun) waitStep(t *testing.T, index int, status stepmodel.StepStatus) {
	f, run := r.f, r.run
	t.Helper()
	f.waitRun(t, func(r stateport.Run) bool {
		steps, err := f.owners.c.store.Steps(t.Context(), r.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range steps {
			if step.Path == run.Admission.Plan.Entries[index].Path {
				return step.Status == status
			}
		}
		return false
	})
}

func (r earlyLogRun) nativeStep(t *testing.T, index int, ended bool) {
	f, run := r.f, r.run
	t.Helper()
	wc := f.argo.ArgoprojV1alpha1().Workflows(f.config.PipelineNamespace)
	w, err := wc.Get(t.Context(), run.Origin.WorkflowName, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := w.Name
	if index > 0 {
		id += "-second"
	}
	pod, err := f.kube.CoreV1().Pods(w.Namespace).Get(t.Context(), w.Name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if index > 0 {
		pod = pod.DeepCopy()
		pod.Name, pod.UID, pod.ResourceVersion = id, types.UID("second-pod-uid"), ""
	}
	entry := run.Admission.Plan.Entries[index]
	pod.Annotations["workflows.argoproj.io/node-id"] = id
	pod.Annotations["workflows.argoproj.io/node-name"] = w.Name + "." + entry.Path
	node := wf.NodeStatus{ID: id, Name: w.Name + "." + entry.Path, DisplayName: entry.Name, TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodeRunning, StartedAt: meta.NewTime(f.clock.Now())}
	pod.Status.Phase = core.PodRunning
	pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(f.clock.Now())}}}}
	w.Status.Phase = wf.WorkflowRunning
	if ended {
		node.Phase, node.FinishedAt = wf.NodeSucceeded, meta.NewTime(f.clock.Now())
		pod.Status.Phase = core.PodSucceeded
		pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{StartedAt: node.StartedAt, FinishedAt: node.FinishedAt}}
		if index == 1 {
			w.Status.Phase, w.Status.FinishedAt = wf.WorkflowSucceeded, node.FinishedAt
		}
	}
	if index > 0 && !ended {
		if _, err = f.kube.CoreV1().Pods(w.Namespace).Create(t.Context(), pod, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	} else {
		if _, err = f.kube.CoreV1().Pods(w.Namespace).Update(t.Context(), pod, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	w.Status.Nodes[id] = node
	if _, err = wc.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}
