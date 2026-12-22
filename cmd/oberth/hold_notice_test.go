package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
)

func TestNoticeReadPickupByTransport(t *testing.T) {
	for _, tc := range []struct {
		transport string
		pickups   int
	}{{"CLI", 0}, {"MCP", 0}, {"HTTP", 0}, {"agent list", 0}} {
		t.Run(tc.transport, func(t *testing.T) { checkNoticeReadPickup(t, tc.transport, tc.pickups) })
	}
}

func checkNoticeReadPickup(t *testing.T, transport string, want int) {
	t.Helper()

	f, pods, caller := heldLogReader(t)
	pickups := trackLogPickups(pods)
	server := liveLogAPI(t, f.svc.Bindings())
	// Ordinary run observation must leave the notice clock alone.
	heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID})
	if *pickups != 0 {
		t.Fatal("run observation picked up hold")
	}
	// Hold listing is passive too.
	heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	if *pickups != 0 {
		t.Fatal("listing picked up hold")
	}
	switch transport {
	case "agent list":
		heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	case "CLI":
		app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
		app.config.Wait = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
		if code := app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail", "--json"}); code != 0 {
			t.Fatal(code, out.String(), diagnostic.String())
		}
	case "MCP":
		raw := heldStatusTool(t, server, "run_logs", apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(true)})
		var result apicontract.LogResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
	case "HTTP":
		req := httptest.NewRequest("GET", "/api/runs/"+f.run.ID+"/logs?step=build&tail=true", nil)
		req.Header.Set("Authorization", "Bearer valid")
		reply := httptest.NewRecorder()
		server.Handler().ServeHTTP(reply, req)
		if reply.Code != 200 {
			t.Fatal(reply.Code, reply.Body.String())
		}
	}
	if *pickups != want {
		t.Fatalf("%s read sent %d native pickups, want %d; diagnostics=%s", transport, *pickups, want, f.errors.String())
	}
}

func trackLogPickups(pods *heldReadPods) *int {
	pickups := 0
	previous := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if len(q.Command) > 1 && q.Command[1] == "pickup" {
			pickups++
			_, err := fmt.Fprintf(q.Err, `oberth-hold: {"t":"held","generation":1,"operation_id":%q,"heldSince":"2026-11-18T01:00:00Z","offered_at":"2026-11-18T01:00:00Z","ttl":1800,"remaining_ms":1800000}`, q.Command[7])
			return err
		}
		return previous(ctx, q)
	}
	return &pickups
}
