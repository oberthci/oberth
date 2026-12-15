package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestEventsFollowCursorAndRestart(t *testing.T) {
	b := fake.Bindings()
	h, reads := standingWatchFollowHandler(t)
	b.EventsWait.Handler = h
	app, out, diagnostic := fixture(t, b)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app.out = &watchStopWriter{out: out, cancel: cancel, lines: 2}
	clock := fake.NewClock()
	observations := fake.NewObservations(b, clock.Now, clock.Nonce)
	server := standingWatchAPI(t, b, observations)
	restarted := false
	app.config.Transport = watchTransport(func(r *http.Request) (*http.Response, error) {
		if *reads == 1 && r.Header.Get("Mcp-Method") == "tools/call" && !restarted {
			restarted = true
			server.BeginDrain()
			server = standingWatchAPI(t, b, observations)
			// A restarted listener briefly refuses reads; the next request resumes its cursor.
			return &http.Response{StatusCode: 503, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"error":{"code":-32001,"message":"Restarting","data":{"code":"unavailable","reason":"Restarting.","remedy":"Read again."}}}`))}, nil
		}
		w := response{httptest.NewRecorder()}
		server.Handler().ServeHTTP(w, r)
		return w.Result(), nil
	})
	if code := app.run(ctx, []string{"events", "wait", "--follow"}); code != 130 {
		t.Fatal(code, diagnostic.String())
	}
	if !restarted || *reads != 2 || strings.Count(out.String(), "Run invented-run finished; next: run_get") != 2 || len(strings.Split(strings.TrimSpace(out.String()), "\n")) != 2 {
		t.Fatal("follow missed/repeated facts", *reads, restarted, out.String())
	}
}

func standingWatchFollowHandler(t *testing.T) (*fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult], *int) {
	t.Helper()
	h := &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{}
	reads := 0
	h.Run = func(context.Context) (apicontract.EventResult, error) {
		reads++
		inputs, _, _ := h.Observed()
		q := inputs[len(inputs)-1]
		if !q.Own || q.TimeoutS != 86400 || len(q.Kinds) != 5 {
			t.Error("unexpected watch filters or timeout", q)
		}
		if reads > 1 && (q.AfterID == nil || *q.AfterID != int64(reads-1)) {
			t.Error("cursor lost after restart", q)
		}
		e := model.AgentEvent{ID: int64(reads), Summary: "Run invented-run finished", NextCommand: `run_get {"id":"invented-run"}`}
		return apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{e}, NextAfterID: int64(reads)}, TimedOut: reads == 2}, nil
	}
	return h, &reads
}

type watchTransport func(*http.Request) (*http.Response, error)

func (f watchTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEventsFollowContinuesDeadlineUntilStopped(t *testing.T) {
	b := fake.Bindings()
	h := &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{}
	reads := 0
	h.Run = func(context.Context) (apicontract.EventResult, error) {
		reads++
		inputs, _, _ := h.Observed()
		if reads == 1 {
			return apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{}, NextAfterID: 9}, TimedOut: true}, nil
		}
		if inputs[len(inputs)-1].AfterID == nil || *inputs[len(inputs)-1].AfterID != 9 {
			t.Error("deadline lost cursor", inputs)
		}
		return apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{{ID: 10, Summary: "Run invented-run held", NextCommand: `run_hold_list {"id":"invented-run"}`}}, NextAfterID: 10}}, nil
	}
	b.EventsWait.Handler = h
	app, out, diagnostic := fixture(t, b)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app.out = &watchStopWriter{out: out, cancel: cancel, lines: 1}
	if code := app.run(ctx, []string{"events", "wait", "--follow"}); code != 130 {
		t.Fatal(code, diagnostic.String())
	}
	if reads != 2 || strings.Count(out.String(), "Run invented-run held") != 1 {
		t.Fatal("follow stopped on deadline or repeated fact", reads, out.String())
	}
}

type watchStopWriter struct {
	out    *bytes.Buffer
	cancel context.CancelFunc
	lines  int
}

func (w *watchStopWriter) Write(p []byte) (int, error) {
	n, err := w.out.Write(p)
	w.lines -= bytes.Count(p, []byte("\n"))
	if w.lines <= 0 {
		w.cancel()
	}
	return n, err
}

func standingWatchAPI(t *testing.T, b apicontract.Bindings, observations apicontract.Observations) *api.Server {
	t.Helper()
	registry, err := api.Builtin(b)
	if err != nil {
		t.Fatal(err)
	}
	clock := fake.NewClock()
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "bearer", Admin: true}, CredentialID: "credential"}
	server, err := api.New(api.Config{Registry: registry, Auth: fake.NewAuth(caller), Observations: observations, Runtime: clock.Runtime(), Classify: publicerr.Classify, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	return server
}

func TestStandingWatchEventRendering(t *testing.T) {
	app, out, _ := fixture(t, fake.Bindings())
	page := apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{{ID: 1, Summary: "Run invented-run held; open by 2026-01-01T01:00:00Z", NextCommand: `run_hold_list {"id":"invented-run"}`}}, NextAfterID: 1}}
	body, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if err = app.render(body, false, commonOptions{resultName: "events_wait"}); err != nil {
		t.Fatal(err)
	}
	if out.String() != page.Events[0].Summary+"; next: "+page.Events[0].NextCommand+"\n" {
		t.Fatal("regular event rendering differs from follow", out.String())
	}
}

func TestEventsFollowKeepsExplicitFilters(t *testing.T) {
	b := fake.Bindings()
	h := &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{{ID: 5, Summary: "Run invented-run held", NextCommand: `run_hold_list {"id":"invented-run"}`}}, NextAfterID: 5}}}
	b.EventsWait.Handler = h
	app, out, diagnostic := fixture(t, b)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app.out = &watchStopWriter{out: out, cancel: cancel, lines: 1}
	if code := app.run(ctx, []string{"events", "wait", "--follow", "--timeout-s", "7", "--after-id", "4", "--kinds", `["run.held"]`, `--run-ids`, `["invented-run"]`}); code != 130 {
		t.Fatal(code, diagnostic.String())
	}
	inputs, _, _ := h.Observed()
	if len(inputs) != 1 {
		t.Fatal(inputs)
	}
	q := inputs[0]
	if q.TimeoutS != 7 || q.AfterID == nil || *q.AfterID != 4 || len(q.Kinds) != 1 || q.Kinds[0] != "run.held" || len(q.RunIDs) != 1 || q.RunIDs[0] != "invented-run" {
		t.Fatal("follow changed explicit filters", q)
	}
}

func TestEventsFollowRejectsOtherOwnershipOrKinds(t *testing.T) {
	for _, args := range [][]string{{"--own=false"}, {"--kinds", `["issue.updated"]`}} {
		b := fake.Bindings()
		b.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{PrepareError: publicerr.New(publicerr.InvalidInput, "Unexpected watch.", "Check watch arguments.", nil)}
		app, _, diagnostic := fixture(t, b)
		if code := app.run(t.Context(), append([]string{"events", "wait", "--follow"}, args...)); code != 2 {
			t.Fatal(code, diagnostic.String())
		}
	}
}
