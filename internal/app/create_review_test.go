package app_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	wfclient "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
)

type rvTransport struct {
	mode        string
	saved       string
	posts, gets int
	visible     bool
}

func (r *rvTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	h := http.Header{"Content-Type": []string{"application/json"}}
	if req.Method == "GET" {
		return r.read(req)
	}
	if req.Method != "POST" || !strings.HasSuffix(req.URL.Path, "/workflows") {
		return nil, fmt.Errorf("unexpected request %s", req.Method)
	}
	r.posts++
	switch r.mode {
	case "late":
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		r.saved = strings.Replace(string(body), `"metadata":{`, `"metadata":{"uid":"late-uid",`, 1)
		h.Set("Content-Type", "text/plain")
		return &http.Response{StatusCode: 502, Header: h, Body: io.NopCloser(strings.NewReader("Bad Gateway")), Request: req}, nil
	case "dial":
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	case "backpressure", "busy":
		return r.backpressure(req)
	case "quota-read-outage":
		return rvStatus(req, 403, "Forbidden", "exceeded quota: builds")
	case "webhook-read-outage":
		return rvStatus(req, 500, "InternalError", "failed calling webhook fixture-webhook: no endpoints available")
	}
	return r.batchReply(req)
}

func (r *rvTransport) batchReply(req *http.Request) (*http.Response, error) {
	switch r.mode {
	case "batch-webhook":
		return rvStatus(req, 500, "InternalError", "webhook has no endpoints")
	case "batch-unavailable":
		return rvStatus(req, 503, "ServiceUnavailable", "API cannot accept creation")
	case "unknown":
		return rvStatus(req, 500, "InternalError", "cluster unavailable")
	}
	return nil, errors.New("unexpected mode")
}

func TestRVWire(t *testing.T) {
	for _, mode := range []string{"late", "dial", "backpressure", "busy", "quota-read-outage", "webhook-read-outage"} {
		t.Run(mode, func(t *testing.T) {
			checkRVWire(t, mode)
		})
	}
}
func checkRVWire(t *testing.T, mode string) {
	t.Helper()
	f, _, _ := failedCreateFixture(t)
	rt := &rvTransport{mode: mode}
	client, err := wfclient.NewForConfig(&rest.Config{Host: "https://fixture.invalid", Transport: rt})
	landedOK(t, err)
	pipeline, err := identityname.Name(identityname.Key{Repository: request().Repository}, identityname.PipelineCI)
	landedOK(t, err)
	workflows := argojob.WorkflowClient{Client: client.ArgoprojV1alpha1(), Namespace: "runs"}
	f.d.Native = newTestExecutor(t, argojob.Config{Workflows: workflows, Runs: f.runs.Store, Progress: f.runs.Store, Accounts: nativefake.Accounts{Names: map[string]string{pipeline: "pipeline-uid"}}, Now: landedClock})
	s, err := app.New(f.d)
	landedOK(t, err)
	defer s.Close(context.Background())
	out, err := s.Deliver(t.Context(), f.gate(t, s))
	landedOK(t, err)
	row, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	t.Logf("POST attempts=%d GET=%d state=%s stored=%s finished=%t uid=%q answer=%q", rt.posts, rt.gets, out.Outcomes[0].State, row.Status, row.FinishedAt != nil, row.Origin.WorkflowUID, out.Lines())
	if mode == "late" {
		checkRVLateWorkflow(t, f, s, rt)
		return
	}
	if rt.posts != 1 || row.Status != stepmodel.RunFailed || out.Outcomes[0].State != "failed" {
		t.Error("expected a single terminal failed submission")
	}
}

func TestRVAnswer(t *testing.T) {
	for _, name := range []string{"webhook", "quota", "throttled", "forbidden", "timeout"} {
		t.Run(name, func(t *testing.T) {
			checkRVAnswer(t, name)
		})
	}
}
func checkRVAnswer(t *testing.T, name string) {
	t.Helper()
	resource := schema.GroupResource{Group: "argoproj.io", Resource: "workflows"}
	f, s, n := failedCreateFixture(t)
	switch name {
	case "quota":
		n.CreateError = apierrors.NewForbidden(resource, "run", errors.New("exceeded quota: builds"))
	case "throttled":
		n.CreateError = apierrors.NewTooManyRequests("retry later", 1)
	case "forbidden":
		n.CreateError = apierrors.NewForbidden(resource, "run", errors.New("user cannot create resource workflows"))
	case "timeout":
		n.CreateError = apierrors.NewTimeoutError("reply lost", 1)
	}
	r := f.gate(t, s)
	out, err := s.Deliver(t.Context(), r)
	landedOK(t, err)
	row, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	first, _, _ := strings.Cut(out.Lines()[0], "\n")
	t.Logf("first=%q stored=%s detail=%q", first, row.Status, row.Detail)
	replay, err := s.Deliver(t.Context(), app.Receive{ID: r.ID})
	landedOK(t, err)
	t.Logf("replay=%q", replay.Lines())
	if name == "timeout" {
		if row.Status != stepmodel.RunQueued || !strings.Contains(strings.Join(out.Lines(), " "), "Inspect this run's fixed Workflow") {
			t.Fatal("ambiguous create has no safe lookup", out)
		}
		return
	}
	if name == "webhook" && (!strings.Contains(replay.Lines()[0], "Push a new commit") || strings.Contains(replay.Lines()[0], "fixture-webhook")) {
		t.Error("failed receive replay loses the remedy and exposes cluster detail")
	}
	if !strings.Contains(strings.ToLower(first), name) {
		t.Error("no cause distinguishing this create failure on the answer line")
	}
}

func TestRVStartup(t *testing.T) {
	for _, name := range []string{"confirmed", "dial", "quota-read-outage", "webhook-read-outage", "timeout"} {
		t.Run(name, func(t *testing.T) {
			f, s, n := failedCreateFixture(t)
			switch name {
			case "dial":
				n.CreateError = &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
			case "quota-read-outage":
				n.CreateError = apierrors.NewForbidden(schema.GroupResource{Group: "argoproj.io", Resource: "workflows"}, "run", errors.New("exceeded quota: builds"))
				n.GetError = apierrors.NewServiceUnavailable("read unavailable")
			case "webhook-read-outage":
				n.GetError = apierrors.NewServiceUnavailable("read unavailable")
			case "timeout":
				n.CreateError = apierrors.NewTimeoutError("reply lost", 1)
			}
			r := f.gate(t, s)
			out, err := s.Deliver(t.Context(), r)
			landedOK(t, err)
			before, err := f.runs.Run(t.Context(), "r1")
			landedOK(t, err)
			landedOK(t, s.Close(t.Context()))
			n.CreateError = nil
			n.GetError = nil
			restarted, err := app.New(f.d)
			landedOK(t, err)
			defer restarted.Close(context.Background())
			recoveryErr := restarted.Recover(t.Context())
			if (recoveryErr != nil) != (name == "timeout") {
				t.Fatal(recoveryErr)
			}
			after, err := f.runs.Run(t.Context(), "r1")
			landedOK(t, err)
			t.Logf("push=%s before=%s after=%s uid=%q posts=%d gets=%d", out.Outcomes[0].State, before.Status, after.Status, after.Origin.WorkflowUID, n.Posts, n.Gets)
			if n.Posts != 1 || (name != "timeout" && (before.Status != stepmodel.RunFailed || after.Status != stepmodel.RunFailed)) {
				t.Error("confirmed failure pending or restart attempted another create")
			}
		})
	}
}

func TestRVPartialFeedback(t *testing.T) {
	f, _, _ := failedCreateFixture(t)
	clock := newDeadlineClock()
	f.d.Deadline = clock.deadline
	entered, release := make(chan struct{}), make(chan struct{})
	f.keeper.KeepFunc = func(ctx context.Context, id string, _ []sourcecontract.Binding) error {
		if id == "r2" {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	s, err := app.New(f.d)
	landedOK(t, err)
	defer s.Close(context.Background())
	defer close(release)
	r := receive()
	r.Source = f.source
	second := r.Updates[0]
	second.Request.RunID = "r2"
	second.Request.Ref.Name = "refs/heads/second"
	r.Updates = append(r.Updates, second)
	_, err = s.Gate(t.Context(), r)
	landedOK(t, err)
	<-clock.calls
	done := make(chan app.PushResult, 1)
	go func() {
		out, err := s.Deliver(t.Context(), r)
		if err != nil {
			t.Error(err)
		}
		done <- out
	}()
	wait := feedbackDeadline(clock)
	<-entered
	row, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	beforeDeadline(t, clock, wait, 10*time.Second)
	out := <-done
	t.Logf("before deadline stored=%s, feedback=%s/%s first=%q", row.Status, out.Outcomes[0].State, out.Outcomes[1].State, out.Lines()[0])
	if row.Status != stepmodel.RunFailed || out.Outcomes[0].State != "failed" || out.Outcomes[1].State != "accepted" {
		t.Error("one slow ref hid an already failed create")
	}
}

func TestRVWriteFailure(t *testing.T) {
	f, s, n := failedCreateFixture(t)
	writeErr := errors.New("injected failure persisting unbound run")
	f.runs.BeforeFail = func(context.Context, string) error { return writeErr }
	r := f.gate(t, s)
	out, err := s.Deliver(t.Context(), r)
	row, readErr := f.runs.Run(t.Context(), "r1")
	landedOK(t, readErr)
	t.Logf("err=%v stored=%s finished=%t posts=%d answer=%q", err, row.Status, row.FinishedAt != nil, n.Posts, out.Lines())
	if !errors.Is(err, writeErr) || !strings.Contains(err.Error(), "r1") || out.Outcomes[0].RunID != "r1" || out.Outcomes[0].State != "accepted" || row.Status != stepmodel.RunQueued || row.FinishedAt != nil || n.Posts != 1 || strings.Contains(strings.Join(out.Lines(), " "), "Push a new commit") {
		t.Error("reports a terminal failure despite failed write")
	}
}

func TestRVManualNextMove(t *testing.T) {
	f, s, n := failedCreateFixture(t)
	r := receive()
	r.Source, r.Updates[0].Run, r.Updates[0].Request.File = f.source, true, ".oberth/walk.yaml"
	_, err := s.Gate(t.Context(), r)
	landedOK(t, err)
	initial, err := s.Deliver(t.Context(), r)
	landedOK(t, err)
	old, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	first, _, _ := strings.Cut(initial.Lines()[0], "\n")
	t.Logf("selected=%s state=%s first=%q", old.Admission.SelectedFile, old.Status, first)
	if old.Status != stepmodel.RunFailed || old.Admission.SelectedFile != ".oberth/walk.yaml" {
		t.Fatal("wrong initial fixture")
	}
	if !strings.Contains(first, "-o oberth.run=1") || !strings.Contains(first, "oberth.file=") {
		t.Fatal("manual push lost its file option", first)
	}
	_, command, ok := strings.Cut(first, "Push a new commit with ")
	if !ok {
		t.Fatal(first)
	}
	// The composition test parses this exact recipe with the receive parser.
	if !strings.Contains(command, "-o 'oberth.file=.oberth/walk.yaml'.") {
		t.Fatal(first)
	}
	n.CreateError = nil
	next := receive()
	next.ID, next.Source, next.Updates[0].Run = "next", f.source, true
	next.Updates[0].Request.File = old.Admission.SelectedFile
	next.Updates[0].Request.RunID = "r2"
	next.Updates[0].Request.Ref.ObjectSHA = strings.Repeat("e", 40)
	next.Updates[0].Request.Ref.CommitSHA = strings.Repeat("e", 40)
	_, err = s.Gate(t.Context(), next)
	landedOK(t, err)
	out, err := s.Deliver(t.Context(), next)
	landedOK(t, err)
	row, err := f.runs.Run(t.Context(), "r2")
	landedOK(t, err)
	t.Logf("following printed push option selected=%s state=%s", row.Admission.SelectedFile, out.Outcomes[0].State)
	if row.Admission.SelectedFile != old.Admission.SelectedFile {
		t.Error("suggestion starts a different Workflow")
	}
}

func TestStartFailedCreateWriteErrorRetainsAcceptedRunID(t *testing.T) {
	f, s, n := failedCreateFixture(t)
	writeErr := errors.New("cannot settle admitted run")
	f.runs.BeforeFail = func(context.Context, string) error { return writeErr }
	out, err := s.StartRun(t.Context(), startRequest("write-error", request()))
	if !errors.Is(err, writeErr) || out.ID != "r1" || out.State != "accepted" || out.Warning != "" || n.Posts != 1 {
		t.Fatal(out, err, n.Posts)
	}
	row, err := f.runs.Run(t.Context(), out.ID)
	landedOK(t, err)
	if row.Status != stepmodel.RunQueued || row.FinishedAt != nil {
		t.Fatal(row)
	}
}

func checkRVLateWorkflow(t *testing.T, f *fixture, s *app.Submitter, rt *rvTransport) {
	t.Helper()

	landedOK(t, s.Close(t.Context()))
	// Missing reads after an attempted POST never authorize a second POST.
	for range 2 {
		absentStart, err := app.New(f.d)
		landedOK(t, err)
		if err := absentStart.Recover(t.Context()); err == nil || !strings.Contains(err.Error(), "Inspect this run's fixed Workflow") {
			t.Fatal("missing read hid uncertainty", err)
		}
		row, err := f.runs.Run(t.Context(), "r1")
		landedOK(t, err)
		if row.Status != stepmodel.RunQueued || row.Origin.WorkflowName == "" || row.Origin.NativeUID() != "" || rt.posts != 1 {
			t.Fatal("restart retried or abandoned an uncertain create", row, rt.posts)
		}
		landedOK(t, absentStart.Close(t.Context()))
	}
	rt.visible = true
	restarted, err := app.New(f.d)
	landedOK(t, err)
	defer restarted.Close(context.Background())
	landedOK(t, restarted.Recover(t.Context()))
	after, err := f.runs.Run(t.Context(), "r1")
	landedOK(t, err)
	t.Logf("after restart=%s uid=%q posts=%d gets=%d detail=%q", after.Status, after.Origin.WorkflowUID, rt.posts, rt.gets, after.Detail)
	w, err := argojob.WorkflowClient{Client: newRVClient(t, rt).ArgoprojV1alpha1(), Namespace: "runs"}.Get(t.Context(), nativebinding.WorkflowName("r1"), metav1.GetOptions{})
	landedOK(t, err)
	t.Logf("direct GET now finds %s with uid=%s", w.Name, w.UID)
	if after.Origin.WorkflowUID != "late-uid" || rt.posts != 1 {
		t.Error("lost recovery of a possibly committed create")
	}
}

func newRVClient(t *testing.T, rt *rvTransport) *wfclient.Clientset {
	t.Helper()
	client, err := wfclient.NewForConfig(&rest.Config{Host: "https://fixture.invalid", Transport: rt})
	landedOK(t, err)
	return client
}

func (r *rvTransport) read(req *http.Request) (*http.Response, error) {
	h := http.Header{"Content-Type": []string{"application/json"}}

	r.gets++
	if r.mode == "late" && r.visible {
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(r.saved)), Request: req}, nil
	}
	if r.mode == "quota-read-outage" || r.mode == "webhook-read-outage" {
		return rvStatus(req, 503, "ServiceUnavailable", "read unavailable")
	}
	return rvStatus(req, 404, "NotFound", "workflows.argoproj.io not found")

}

func rvStatus(req *http.Request, code int, reason, message string) (*http.Response, error) {
	body := fmt.Sprintf(`{"kind":"Status","apiVersion":"v1","status":"Failure","message":%q,"reason":%q,"code":%d}`, message, reason, code)
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func (r *rvTransport) backpressure(req *http.Request) (*http.Response, error) {
	if r.posts == 1 {
		code, reason, message := 429, "TooManyRequests", "request throttled"
		if r.mode == "busy" {
			code, reason, message = 503, "ServiceUnavailable", "busy"
		}
		response, _ := rvStatus(req, code, reason, message)
		response.Header.Set("Retry-After", "1")
		return response, nil
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	saved := strings.Replace(string(body), `"metadata":{`, `"metadata":{"uid":"unexpected-repost",`, 1)
	return &http.Response{StatusCode: 201, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(saved)), Request: req}, nil
}
