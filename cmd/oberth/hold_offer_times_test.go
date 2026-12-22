package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
)

func TestNativeOfferTimesReachMCPAndCLI(t *testing.T) {
	f := newHeldStatusFixture(t)
	failed := f.owner.c.clock.Now().Add(-10 * time.Minute)
	offered := f.owner.c.clock.Now()
	pods := f.config.Pods.(*argofake.Pods)
	transport := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		out := q.Err
		var buf bytes.Buffer
		q.Err = &buf
		if err := transport(ctx, q); err != nil {
			return err
		}
		var reply map[string]any
		if err := json.Unmarshal(bytes.TrimPrefix(buf.Bytes(), []byte("oberth-hold: ")), &reply); err != nil {
			return err
		}
		reply["offered_at"], reply["heldSince"] = offered, failed
		if _, err := out.Write([]byte("oberth-hold: ")); err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(reply)
	}
	f.observe(t)
	raw := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	var page apicontract.HoldPage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Holds) != 1 {
		t.Fatal(string(raw), err)
	}
	if !page.Holds[0].HeldSince.Equal(failed) || !page.Holds[0].OfferedAt.Equal(offered) {
		t.Fatal("MCP lost failure/offer distinction", string(raw))
	}
	app, out, diagnostic := fixture(t, f.svc.Bindings())
	if code := app.run(t.Context(), []string{"run", "hold", "list", f.run.ID}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	for _, at := range []time.Time{failed, offered} {
		if !strings.Contains(out.String(), at.Format(time.RFC3339Nano)) {
			t.Fatal("CLI lost timestamp", at, out.String())
		}
	}
}
