package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Native TLS close coverage lives in internal/client. This adapter carries its
// handshake trace and EOF through the real CLI wait and log-follow producers.
func cliForwardGap(t *testing.T, app *application, tool string) *int {
	t.Helper()
	clock := fake.NewClock()
	started := clock.Now()
	app.config.Now = clock.Now
	app.config.Wait = func(_ context.Context, d time.Duration) error { clock.Advance(d); return nil }
	base := app.config.Transport
	failures := 0
	app.config.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == apicontract.CommandLeaseEndPath {
			return base.RoundTrip(r)
		}
		body, err := r.GetBody()
		if err != nil {
			return nil, err
		}
		var req struct{ Params struct{ Name string } }
		err = json.NewDecoder(body).Decode(&req)
		_ = body.Close()
		if err != nil {
			return nil, err
		}
		if req.Params.Name == tool && clock.Now().Sub(started) < 15*time.Second {
			failures++
			httptrace.ContextClientTrace(r.Context()).TLSHandshakeStart()
			return nil, io.EOF
		}
		return base.RoundTrip(r)
	})
	return &failures
}

func TestSSHForwardCLIRunWait(t *testing.T) {
	bindings := fake.Bindings()
	bindings.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunPassed}}}
	app, out, diagnostic := fixture(t, bindings)
	failures := cliForwardGap(t, &app, "run_wait")
	code := app.run(t.Context(), []string{"run", "wait", "12345678", "--timeout-s", "90", "--json"})
	var result apicontract.WaitResult
	if json.Unmarshal(out.Bytes(), &result) != nil || code != 0 || result.Run == nil || result.Run.Status != stepmodel.RunPassed || *failures != 15 || strings.Count(diagnostic.String(), "Server is not answering; trying again for up to 75 s.\n") != 1 || strings.Contains(diagnostic.String(), "No reply yet") {
		t.Fatal(code, *failures, out.String(), diagnostic.String())
	}
}

func TestSSHForwardCLILogFollow(t *testing.T) {
	state := terminalLogRace{finishAfterRead: 1}
	bindings := fake.Bindings()
	bindings.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) { return state.status(t) }}
	bindings.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
		return func(context.Context) (apicontract.LogResult, error) { return state.page(t, q), nil }, nil
	})
	app, out, diagnostic := fixture(t, bindings)
	failures := cliForwardGap(t, &app, "run_logs")
	code := app.run(t.Context(), []string{"log", "12345678", "build"})
	if code != 0 || *failures != 15 || state.reads != 2 || strings.Count(diagnostic.String(), "Server is not answering; trying again for up to 75 s.\n") != 1 || strings.Contains(diagnostic.String(), "No reply yet") {
		t.Fatal(code, *failures, state.reads, diagnostic.String())
	}
	for _, line := range []string{"before-rotation\n", "after-rotation\n"} {
		if strings.Count(out.String(), line) != 1 {
			t.Fatal("lost or repeated log bytes", out.String())
		}
	}
}
