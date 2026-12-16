package main

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type runWaitLoopCase struct {
	name              string
	seconds           int
	until             string
	status            stepmodel.RunStatus
	timedOut, refusal bool
	calls             int
	elapsed           time.Duration
}

func TestRunWaitContinuesToRequestedDeadline(t *testing.T) {
	t.Parallel()
	for _, tc := range []runWaitLoopCase{
		{name: "passed", seconds: 1800, status: stepmodel.RunPassed, calls: 2, elapsed: 900 * time.Second},
		{name: "failed", seconds: 1800, status: stepmodel.RunFailed, calls: 2, elapsed: 900 * time.Second},
		{name: "cancelled", seconds: 1800, status: stepmodel.RunCancelled, calls: 2, elapsed: 900 * time.Second},
		{name: "deadline", seconds: 1800, timedOut: true, calls: 3, elapsed: 1800 * time.Second},
		{name: "remaining deadline", seconds: 1300, timedOut: true, calls: 3, elapsed: 1300 * time.Second},
		{name: "short deadline", seconds: 300, timedOut: true, calls: 1, elapsed: 300 * time.Second},
		{name: "refusal", seconds: 1800, refusal: true, calls: 2, elapsed: 600 * time.Second},
		{name: "held", seconds: 1800, until: "held", status: stepmodel.RunRunning, calls: 2, elapsed: 900 * time.Second},
		{name: "any", seconds: 1800, until: "any", status: stepmodel.RunRunning, calls: 2, elapsed: 900 * time.Second},
		{name: "zero default", seconds: 0, status: stepmodel.RunPassed, calls: 2, elapsed: 900 * time.Second},
		{name: "omitted default", seconds: -1, status: stepmodel.RunPassed, calls: 2, elapsed: 900 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, format := range []string{"text", "json"} {
				t.Run(format, func(t *testing.T) { checkRunWaitLoop(t, tc, format) })
			}
		})
	}
}

type runWaitLoopServer struct {
	tc         runWaitLoopCase
	start, now time.Time
	calls      int
}

func (s *runWaitLoopServer) prepare(t *testing.T, q apicontract.RunWaitArgs) (apicontract.Call[apicontract.WaitResult], error) {
	t.Helper()
	s.calls++
	if s.calls > s.tc.calls {
		t.Fatal("wait exceeded original deadline")
	}
	seconds := s.tc.seconds
	if seconds <= 0 {
		seconds = 86400
	}
	if q.ID != "deadbeef" || q.TimeoutS != min(600, seconds-int(s.now.Sub(s.start)/time.Second)) || q.Until != s.tc.until {
		t.Fatal("invalid wait", q)
	}
	if s.tc.refusal && s.calls == 2 {
		return nil, publicerr.New(publicerr.Unavailable, "Observation limit reached.", "Release an observation and call again.", nil)
	}
	return func(context.Context) (apicontract.WaitResult, error) {
		duration := time.Duration(q.TimeoutS) * time.Second
		result := apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}, TimedOut: true}
		if !s.tc.timedOut && s.calls == 2 {
			duration = 300 * time.Second
			result.TimedOut = false
			result.Run.Status = s.tc.status
		}
		s.now = s.now.Add(duration)
		return result, nil
	}, nil
}

func checkRunWaitLoop(t *testing.T, tc runWaitLoopCase, format string) {
	t.Helper()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	server := &runWaitLoopServer{tc: tc, start: start, now: start}
	b := fake.Bindings()
	if tc.until == "held" {
		b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{RunID: "deadbeef", Step: "build", NodeID: "node", PodUID: "pod", Generation: 1, Actionable: true}, PodName: "held-pod"}}}}
	}
	b.RunWait.Handler = apicontract.HandlerFunc[apicontract.RunWaitArgs, apicontract.WaitResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunWaitArgs) (apicontract.Call[apicontract.WaitResult], error) {
		return server.prepare(t, q)
	})
	app, out, diagnostic := fixture(t, b)
	app.config.Now = func() time.Time { return server.now }
	args := []string{"run", "wait", "deadbeef"}
	if tc.seconds >= 0 {
		args = append(args, "--timeout-s", strconv.Itoa(tc.seconds))
	}
	if tc.until != "" {
		args = append(args, "--until", tc.until)
	}
	if format == "json" {
		args = append(args, "--json")
	}
	wantCode := 0
	if tc.refusal || tc.status == stepmodel.RunFailed || tc.status == stepmodel.RunCancelled {
		wantCode = 1
	}
	code := app.run(t.Context(), args)
	if code != wantCode || server.calls != tc.calls || server.now.Sub(start) != tc.elapsed {
		t.Fatalf("code=%d calls=%d elapsed=%s output=%s diagnostic=%s", code, server.calls, server.now.Sub(start), out, diagnostic)
	}
	output := out.String()
	if tc.refusal {
		output += diagnostic.String()
	}
	checkRunWaitLoopOutput(t, tc, output, format)
}

func checkRunWaitLoopOutput(t *testing.T, tc runWaitLoopCase, output, format string) {
	t.Helper()
	if tc.refusal {
		if !strings.Contains(strings.ToLower(output), "observation limit reached") || !strings.Contains(output, "Release an observation and call again.") {
			t.Fatal(output)
		}
		if strings.Contains(output, "timed_out") || strings.Contains(output, "Wait timed out") {
			t.Fatal("refusal reported as timeout", output)
		}
	} else if format == "json" {
		var result apicontract.WaitResult
		if err := json.Unmarshal([]byte(output), &result); err != nil || result.TimedOut != tc.timedOut {
			t.Fatal(output, err)
		}
	} else if strings.Contains(output, "Wait timed out") != tc.timedOut {
		t.Fatal(output)
	}
}
