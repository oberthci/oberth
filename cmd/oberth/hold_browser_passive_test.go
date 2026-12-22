package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestBrowserHeldLogsArePassive(t *testing.T) {
	for _, path := range []string{"/logs?step=build&tail=true", "/containerlog?node_id=node&container=main&tail=true"} {
		t.Run(path, func(t *testing.T) {
			checkBrowserHeldLogPassive(t, path)
		})
	}
}

func checkBrowserHeldLogPassive(t *testing.T, path string) {
	t.Helper()
	f, pods, caller := heldLogReader(t)
	pickups := 0
	previous := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if len(q.Command) > 1 && q.Command[1] == "pickup" {
			pickups++
			_, err := fmt.Fprint(q.Err, `oberth-hold: {"t":"held","generation":1,"operation_id":"logs","heldSince":"2026-11-18T01:00:00Z","offered_at":"2026-11-18T01:00:00Z","ttl":1800,"remaining_ms":1800000}`)
			return err
		}
		return previous(ctx, q)
	}
	bindings := f.svc.Bindings()
	registry, err := api.Builtin(bindings)
	if err != nil {
		t.Fatal(err)
	}
	clock := apifake.NewClock()
	server, err := api.New(api.Config{Registry: registry, Views: f.svc.Views(), Auth: apifake.NewAuth(caller), Runtime: clock.Runtime(), Classify: publicerr.Classify, Diagnostics: &apifake.Diagnostics{}, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil)), Streams: &apifake.Streams{}, Enroll: &apifake.Handler[model.InviteRedemption, model.InviteCertificate]{}, Observations: apifake.NewObservations(bindings, clock.Now, clock.Nonce)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	req := httptest.NewRequest("GET", "/api/runs/"+f.run.ID+path, nil)
	req.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, req)
	if reply.Code != 200 || !strings.Contains(reply.Body.String(), "held failure tail") {
		t.Fatal("browser log read failed", reply.Code, reply.Body.String())
	}
	if pickups != 0 {
		t.Errorf("passive browser GET %s sent %d native pickup commands; want 0", path, pickups)
	}
	r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil || r.Origin.Assisted || len(r.Assistance.Cycles) != 0 {
		t.Errorf("browser log view recorded pickup: %+v, %v", r.Assistance, err)
	}
}
