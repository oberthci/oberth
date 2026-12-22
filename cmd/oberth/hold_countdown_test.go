package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
)

func TestPublicHoldCountdownWindows(t *testing.T) {
	for _, window := range []struct {
		name, reason string
		seconds      int64
	}{
		{"unpicked", "notice window", 300},
		{"picked-up", "assist window", 1800},
		{"native-subsecond", "native deadline", 8},
	} {
		t.Run(window.name, func(t *testing.T) {
			checkPublicHoldWindow(t, window.seconds, window.reason)
		})
	}
}

func checkPublicHoldWindow(t *testing.T, seconds int64, reason string) {
	t.Helper()
	f := newHeldStatusFixture(t)
	remaining := configureHoldCountdown(f, seconds, reason)
	f.observe(t)
	server := liveLogAPI(t, f.svc.Bindings())
	for _, tool := range []struct {
		name string
		args any
	}{
		{"run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID}},
		{"run_get", apicontract.RunGetArgs{ID: f.run.ID}},
		{"run_list", apicontract.RunListArgs{Held: true}},
	} {
		checkHoldCountdown(t, heldStatusTool(t, server, tool.name, tool.args), remaining, reason)
	}
	// This is the dashboard payload consumed by the web hold countdown.
	request := httptest.NewRequest("GET", "/api/runs/"+f.run.ID+"?view=dashboard", nil)
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if reply.Code != 200 {
		t.Fatal(reply.Code, reply.Body.String())
	}
	checkHoldCountdown(t, reply.Body.Bytes(), remaining, reason)
	for _, words := range [][]string{
		{"run", "hold", "list", f.run.ID, "--json"},
		{"run", "get", f.run.ID, "--json"},
		{"run", "list", "--held", "--json"},
	} {
		out, diagnostic, code := runAgreementCLI(t, f, words)
		if code != 0 {
			t.Fatal(code, diagnostic)
		}
		checkHoldCountdown(t, []byte(out), remaining, reason)
	}
	out, diagnostic, code := runAgreementCLI(t, f, []string{"run", "hold", "list", f.run.ID})
	if code != 0 || !strings.Contains(out, fmt.Sprintf("remaining seconds: %d", (remaining+999)/1000)) {
		t.Fatal("CLI countdown differs", code, out, diagnostic)
	}
	// Public serialization must not replace the configured TTL used internally.
	holds, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 || holds[0].SecondsAfterOpen != 1800 {
		t.Fatal("configured native TTL changed", holds, err)
	}
}

func configureHoldCountdown(f *heldStatusFixture, seconds int64, reason string) int64 {
	start := f.owner.c.clock.Now().Add(-7500 * time.Millisecond)
	remaining := start.Add(time.Duration(seconds) * time.Second).Sub(f.owner.c.clock.Now()).Milliseconds()
	pods := f.config.Pods.(*argofake.Pods)
	original := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if len(q.Command) < 2 || q.Command[1] != "status" {
			return original(ctx, q)
		}
		if _, err := fmt.Fprint(q.Err, "oberth-hold: "); err != nil {
			return err
		}
		return json.NewEncoder(q.Err).Encode(map[string]any{"t": "held", "generation": 1, "original_exit": 7, "heldSince": start, "offered_at": start, "ttl": 1800, "remaining_ms": remaining, "clock_reason": reason})
	}
	return remaining
}

func checkHoldCountdown(t *testing.T, raw []byte, remaining int64, reason string) {
	t.Helper()
	// Hold lists and run records share holds; run lists wrap the record in runs.
	var value struct {
		Holds         []model.LiveHold        `json:"holds"`
		Runs          []apicontract.RunRecord `json:"runs"`
		DisplayReason string                  `json:"display_reason"`
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	if value.Runs != nil {
		if len(value.Runs) != 1 {
			t.Fatalf("held list changed: %s", raw)
		}
		value.Holds, value.DisplayReason = value.Runs[0].Holds, value.Runs[0].DisplayReason
	}
	if len(value.Holds) != 1 {
		t.Fatalf("missing hold: %s", raw)
	}
	h := value.Holds[0]
	want := (remaining + 999) / 1000
	if h.SecondsAfterOpen != 1800 || h.RemainingMS != remaining || h.ClockReason != reason {
		t.Errorf("countdown disagrees: %+v; want %ds", h, want)
	}
	var wire any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	checkHoldClockNames(t, wire, want)
	checkHoldListReason(t, h.Reason)
	checkHoldListReason(t, value.DisplayReason)
}

func checkHoldClockNames(t *testing.T, value any, remaining int64) {
	t.Helper()
	switch v := value.(type) {
	case map[string]any:
		if _, ok := v["remaining_ms"]; ok {
			if v["seconds_after_open"] != float64(1800) || v["remaining_seconds"] != float64(remaining) {
				t.Errorf("clock names: %+v", v)
			}
		}
		for _, child := range v {
			checkHoldClockNames(t, child, remaining)
		}
	case []any:
		for _, child := range v {
			checkHoldClockNames(t, child, remaining)
		}
	}
}
