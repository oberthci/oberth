//go:build linux

package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/restartretry"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
	core "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	typed "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	fakerest "k8s.io/client-go/rest/fake"
)

// Keep the composed native adapter, replacing only the fake cluster's log body.
type cursorLogCluster struct {
	kubernetes.Interface
	text *atomic.Pointer[string]
}

func (c cursorLogCluster) CoreV1() typed.CoreV1Interface {
	return cursorLogCore{CoreV1Interface: c.Interface.CoreV1(), text: c.text}
}

type cursorLogCore struct {
	typed.CoreV1Interface
	text *atomic.Pointer[string]
}

func (c cursorLogCore) Pods(namespace string) typed.PodInterface {
	return cursorLogPods{PodInterface: c.CoreV1Interface.Pods(namespace), text: c.text}
}

type cursorLogPods struct {
	typed.PodInterface
	text *atomic.Pointer[string]
}

func (p cursorLogPods) GetLogs(_ string, opts *core.PodLogOptions) *rest.Request {
	client := &fakerest.RESTClient{NegotiatedSerializer: scheme.Codecs.WithoutConversion(), GroupVersion: core.SchemeGroupVersion,
		Client: fakerest.CreateHTTPClient(func(*http.Request) (*http.Response, error) {
			body := io.NopCloser(strings.NewReader(*p.text.Load()))
			if opts.Follow {
				body = &cursorLogSource{text: p.text}
			}
			return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
		}),
	}
	return client.Request()
}

type cursorLogSource struct {
	text   *atomic.Pointer[string]
	offset int
}

func (s *cursorLogSource) Read(p []byte) (int, error) {
	n := copy(p, (*s.text.Load())[s.offset:])
	s.offset += n
	if n == 0 {
		return 0, io.ErrNoProgress
	}
	return n, nil
}

func (*cursorLogSource) Close() error { return nil }

func TestComposedLogFollowerSurvivesServerRestart(t *testing.T) {
	for _, ended := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "ended in gap"}[ended], func(t *testing.T) {
			checkComposedLogFollowerRestart(t, ended)
		})
	}
}

//nolint:contextcheck // Server lifecycle uses the test context independently of client request deadlines.
func checkComposedLogFollowerRestart(t *testing.T, ended bool) {
	f := composeFixture(t, composeBinary(t))
	text := &atomic.Pointer[string]{}
	text.Store(new("before restart\n"))
	var finishCapture func()
	native := f.deps.constructors.NativeNew
	f.deps.constructors.NativeNew = func(ctx context.Context, c *composition) (Part, error) {
		c.owners.cluster.Kube = cursorLogCluster{Interface: f.kube, text: text}
		return native(ctx, c)
	}
	f.prepareCommit(t)
	f.prepareAdministrator(t)
	stop, done := f.run(t)
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	if output, err := f.pushResult(t, "refs/heads/log-restart", "-o", "oberth.run=1"); err != nil {
		t.Fatal(output, err)
	}
	run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
	f.deliverSource(t, run)
	f.waitRun(t, func(r stateport.Run) bool { return r.Status == stepmodel.RunRunning })
	app, out, diagnostic := f.revokeApplication(t)
	poll := cursorLogPoll(t)
	phase := 0
	// Resolve each connection against the current listener across the restart.
	app.config.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if phase == 1 {
			return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
		}
		return f.listener(f.config.Listen.HTTPS).dial(ctx, network, address)
	}
	app.config.Wait = func(context.Context, time.Duration) error {
		switch phase {
		case 0:
			if !cursorLogLineShown(t, out.String(), "before restart\n") {
				return poll("the line before the restart", out)
			}
			stopCursorServer(t, stop, done)
			text.Store(new("before restart\nafter restart\n"))
			if ended {
				f.finishNative(t, run)
				build := f.deps.constructors.NativeNew
				f.deps.constructors.NativeNew = func(ctx context.Context, c *composition) (Part, error) {
					finishCapture = f.pendingNativeLog(t, run, *text.Load())
					return build(ctx, c)
				}
			}
			phase = 1
		case 1:
			// This wait belongs to the existing connection recovery loop.
			restartCursorServer(t, f, ended)
			phase = 2
		case 2:
			if ended {
				completeCursorCapture(t, f, run, finishCapture)
				phase = 3
				return nil
			}
			if !cursorLogLineShown(t, out.String(), "after restart\n") {
				return poll("the line after the restart", out)
			}
			f.finishNative(t, run)
			f.waitLogProjection(t)
			phase = 3
		default:
			// The capture can commit after the terminal status, so more polls are right.
			return poll("the end of the log after the run passed", out)
		}
		return nil
	}
	code := app.run(t.Context(), []string{"log", run.ID, "build"})
	if phase != 3 {
		t.Errorf("follower ended in phase %d, want 3", phase)
	}
	checkCursorLogEnd(t, code, withoutReconnectNotice(diagnostic.String()))
	requireCursorLogLine(t, out.String(), "before restart\n")
	requireCursorLogLine(t, out.String(), "after restart\n")
	if t.Failed() {
		t.Logf("output:\n%s", out.String())
	}
}

func restartCursorServer(t *testing.T, f *composedFixture, ended bool) {
	t.Helper()
	f.restartChannels(t)
	_, restarted := f.run(t)
	f.checkStarting(t, restarted)
	f.waitStarted(t, restarted)
	if ended {
		f.waitLogProjection(t)
	}
}

// withoutReconnectNotice drops the one notice that a client prints when a
// restart takes over two seconds, which depends on the load of the machine.
func withoutReconnectNotice(diagnostic string) string {
	return strings.Replace(diagnostic, "Server is not answering; trying again for up to 75 s.\n", "", 1)
}

func checkCursorLogEnd(t *testing.T, code int, diagnostic string) {
	t.Helper()
	if code != 0 {
		t.Errorf("log exit code is %d, want 0", code)
	}
	if diagnostic != "" {
		t.Errorf("log diagnostic is %q, want none", diagnostic)
	}
}

func requireCursorLogLine(t *testing.T, output, line string) {
	t.Helper()
	if n := strings.Count(output, line); n != 1 {
		t.Errorf("log shows line %q %d times, want once; output:\n%s", line, n, output)
	}
}

// cursorLogLineShown stops at a repeated line. A page without the line yet is
// no loss while the follower still polls.
func cursorLogLineShown(t *testing.T, output, line string) bool {
	t.Helper()
	n := strings.Count(output, line)
	if n > 1 {
		t.Fatalf("log shows line %q %d times, want once; output:\n%s", line, n, output)
	}
	return n == 1
}

// cursorLogPoll pauses the follower between two polls. The fixture deadline,
// not a number of polls, ends a follower that never gets what it waits for.
func cursorLogPoll(t *testing.T) func(string, *bytes.Buffer) error {
	t.Helper()
	until, cancel := testwait.Context(t)
	t.Cleanup(cancel)
	return func(awaited string, out *bytes.Buffer) error {
		if err := restartretry.Wait(until, 50*time.Millisecond); err != nil {
			t.Fatalf("follower still waits for %s: %v; output:\n%s", awaited, err, out.String())
		}
		return nil
	}
}

func stopCursorServer(t *testing.T, stop context.CancelFunc, done <-chan error) {
	t.Helper()
	stop()
	deadline, cancel := testwait.Context(t)
	defer cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline.Done():
		t.Fatal("server did not stop", deadline.Err())
	}
}

func completeCursorCapture(t *testing.T, f *composedFixture, run stateport.Run, finish func()) {
	t.Helper()
	entries, err := f.owners.c.logs.Containers(t.Context(), run.ID)
	if err != nil || len(entries) != 1 || entries[0].State != runlog.Copying || finish == nil {
		t.Fatal("terminal projection did not precede capture", entries, err)
	}
	t.Log("terminal run and source page observed while capture is still copying")
	finish()
}
