package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

type heldReadPods struct {
	*liveLogPods
	fault   error
	stalled bool
}

func (p *heldReadPods) Logs(ctx context.Context, name string, options core.PodLogOptions) (io.ReadCloser, error) {
	if p.stalled {
		p.Opens++
		return &stalledHeldLog{ctx: ctx, closed: &p.closed}, nil
	}
	if p.fault != nil {
		return nil, p.fault
	}
	return p.liveLogPods.Logs(ctx, name, options)
}

// A non-following log request must still be bounded if its transport never ends.
type stalledHeldLog struct {
	ctx    context.Context
	closed *bool
}

func (s *stalledHeldLog) Read([]byte) (int, error) { <-s.ctx.Done(); return 0, s.ctx.Err() }
func (s *stalledHeldLog) Close() error             { *s.closed = true; return nil }

func heldLogReader(t *testing.T) (*heldStatusFixture, *heldReadPods, apicontract.Caller) {
	t.Helper()
	f := newHeldStatusFixture(t)
	t.Cleanup(func() { f.owner.sources.closeRun("") })
	pods := &heldReadPods{liveLogPods: &liveLogPods{Pods: *f.config.Pods.(*argofake.Pods), text: "assertion failed\nheld failure tail\n"}}
	pods.Object.Spec.Containers = []core.Container{{Name: "main"}}
	f.config.Pods = pods
	f = heldStatusFor(t, f.owner, f.config, f.run.ID)
	f.observe(t)
	f.owner.native = f.observed
	p := pods.Object
	entry := runlog.ContainerLog{NodeID: "node", Step: f.run.Admission.Plan.Entries[0].Path, PodUID: string(p.UID), PodName: p.Name, Namespace: p.Namespace, Container: "main", Main: true, State: runlog.Following}
	if err := f.owner.c.logs.Track(t.Context(), f.run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
	upstream, _, _ := strings.Cut(f.run.Repo, "/")
	caller := apicontract.Caller{Actor: actor.Actor{Identity: f.run.Origin.Actor, AuthMethod: "cert", Scope: []string{upstream}}, CredentialID: "pusher"}
	if caller.Actor.Admin {
		t.Fatal("fixture pusher is an administrator")
	}
	get, err := f.svc.PrepareRunGet(t.Context(), caller, apicontract.RunGetArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	record, err := get(t.Context())
	if err != nil || len(record.Steps) != 1 || record.Steps[0].Status != stepmodel.StepHeld {
		t.Fatal("fixture did not expose a live held step to its pusher", record, err)
	}
	return f, pods, caller
}

func TestHeldLogTailAsPusher(t *testing.T) {
	t.Parallel()
	for _, tool := range []bool{false, true} {
		t.Run(map[bool]string{false: "CLI", true: "run_logs"}[tool], func(t *testing.T) {
			f, pods, caller := heldLogReader(t)
			// Reproduce the production failure: exec is unavailable, but Pod logs exist.
			execs := 0
			pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
				execs++
				return errors.New(`unable to upgrade connection: container not found ("main")`)
			}
			app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
			app.config.Wait = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
			args := []string{"log", f.run.ID, "build", "--tail"}
			if tool {
				args = []string{"tool", "run_logs", `{"id":"` + f.run.ID + `","step":"build","tail":true}`, "--json"}
			}
			if code := app.run(t.Context(), args); code != 0 || !strings.Contains(out.String(), "held failure tail") || execs != 1 || pods.Opens != 1 || !pods.closed {
				t.Fatal("pusher could not read live held tail", code, out.String(), diagnostic.String(), execs, pods.Opens)
			}
		})
	}
}

func TestHeldLogTailExplainsReadFailure(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		fault  error
		reason string
	}{
		{"transport", errors.New("private transport failure"), "Live log is unavailable."},
		{"deadline", context.DeadlineExceeded, "Live log read timed out."},
		{"forbidden", apierrors.NewForbidden(schema.GroupResource{Resource: "pods/log"}, "private-pod", errors.New("private policy")), "Live log access denied."},
		{"stalled stream", nil, "Live log read timed out."},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, pods, caller := heldLogReader(t)
			pods.fault = test.fault
			pods.stalled = test.name == "stalled stream"
			synctest.Test(t, func(t *testing.T) {
				app, _, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
				app.config.Wait = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
				if code := app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail"}); code != 1 {
					t.Fatal("failed tail succeeded", code)
				}
				checkHeldLogDiagnostic(t, diagnostic.String(), test.reason)
				if pods.stalled {
					if pods.Opens != 1 || !pods.closed {
						t.Fatal("timed-out log source was not closed", pods.Opens, pods.closed)
					}
					return
				}
				checkHeldLogServiceFailure(t, f, caller)
			})
		})
	}
}

func checkHeldLogDiagnostic(t *testing.T, text, reason string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) < 2 || len(lines[0]) > 40 || lines[0] != reason || !strings.Contains(text, "retry") || strings.Contains(text, "Command failed") || strings.Contains(text, "private") {
		t.Fatal("log refusal lost its reason or remedy", text)
	}
}

func checkHeldLogServiceFailure(t *testing.T, f *heldStatusFixture, caller apicontract.Caller) {
	t.Helper()
	call, err := f.svc.PrepareRunLogs(liveLogContext(t), caller, apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = call(liveLogContext(t))
	if err == nil || publicerr.Classify(err).Code() != publicerr.Unavailable {
		t.Fatal("run_logs hid failed native read", err)
	}
}

func TestHeldLogTailWholeRunIsFinite(t *testing.T) {
	t.Parallel()
	f, pods, caller := heldLogReader(t)
	execs := 0
	pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		execs++
		return errors.New("exec unavailable")
	}
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.DeadlineExceeded }
	if code := app.run(t.Context(), []string{"log", f.run.ID, "--tail"}); code != 0 || waits != 0 || execs != 1 || pods.Opens != 1 || !pods.closed || strings.Count(out.String(), "held failure tail\n") != 1 {
		t.Fatal("whole-run held tail did not remain a finite log snapshot", code, waits, execs, pods.Opens, out.String(), diagnostic.String())
	}
}
