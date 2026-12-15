package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestStandingWatchResumesExistingTaskAfterDrain(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			now := time.Unix(0, 0)
			counts := [2]int{}
			c := newProgressWatchClient(t, &now, io.Discard, &counts)
			defer c.Close()
			base := c.http.Transport
			interrupted := false
			c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Mcp-Method") == "tasks/get" && !interrupted {
					interrupted = true
					return protocolResponse(r, status, map[string]any{"jsonrpc": "2.0", "id": json.RawMessage("1"), "error": map[string]any{"code": -32001, "message": "Server is restarting.", "data": map[string]string{"code": "unavailable", "reason": "Server is restarting.", "remedy": "Read state after reconnecting."}}}), nil
				}
				return base.RoundTrip(r)
			})
			out, err := c.ObserveEvents(t.Context(), apicontract.EventsWaitArgs{Own: true, TimeoutS: 86400})
			if err != nil || !out.TimedOut || out.NextAfterID != 9 || counts[0] != 1 || counts[1] == 0 {
				t.Fatalf("watch stopped at server drain instead of resuming existing task: creates=%d reads=%d result=%+v err=%v", counts[0], counts[1], out, err)
			}
		})
	}
}

func TestStandingWatchTaskDrainStops(t *testing.T) {
	for _, mode := range []string{"deadline", "refusal", "protocol", "cancel", "identity"} {
		t.Run(mode, func(t *testing.T) { checkWatchTaskDrainStops(t, mode) })
	}
}

func checkWatchTaskDrainStops(t *testing.T, mode string) {
	t.Helper()
	start := time.Unix(1, 0)
	now := start
	calls := 0
	code := -32001
	if mode == "refusal" {
		code = -32602
	}
	status := http.StatusOK
	if mode == "protocol" {
		code, status = -32020, http.StatusServiceUnavailable
	}
	c, err := New(Config{Options: Options{URL: "https://127.0.0.1"}, Now: func() time.Time { return now }, Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		var params struct {
			TaskID string `json:"taskId"`
		}
		if json.Unmarshal(req.Params, &params) != nil || req.Method != "tasks/get" || params.TaskID != "retained-task" {
			t.Fatal("recovery replaced its task", req)
		}
		calls++
		return protocolResponse(r, status, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": code, "message": "Unavailable.", "data": map[string]string{"code": "unavailable", "reason": "Unavailable.", "remedy": "Read state."}}}), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.tokenFile = privateFile(t, "watch-token", []byte("first"))
	c.wait = func(ctx context.Context, d time.Duration) error {
		now = now.Add(d)
		switch mode {
		case "cancel":
			return context.Canceled
		case "identity":
			return WritePrivate(c.tokenFile, []byte("changed"))
		}
		return ctx.Err()
	}
	_, err = c.readEventTask(t.Context(), "retained-task")
	checkWatchDrainOutcome(t, mode, calls, taskOutcome{elapsed: now.Sub(start), err: err})
}

func checkWatchDrainOutcome(t *testing.T, mode string, calls int, result taskOutcome) {
	t.Helper()
	err := result.err
	if err == nil {
		t.Fatal("recovery ignored stop condition", mode)
	}
	if mode == "deadline" {
		if result.elapsed < 70*time.Second || result.elapsed > 75*time.Second || calls < 2 {
			t.Fatal("outage was not bounded", result.elapsed, calls, err)
		}
	} else if calls != 1 {
		t.Fatal("repeated a stopped read", mode, calls, err)
	}
	if mode == "cancel" && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if mode == "refusal" && !strings.Contains(err.Error(), "Unavailable.") {
		t.Fatal("lost server refusal", err)
	}
}
