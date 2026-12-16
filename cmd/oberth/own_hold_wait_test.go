package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPushChannelStartsAndDeliversOwnHeldRun(t *testing.T) {
	f := newHeldStatusFixture(t)
	seedChannelStartHistory(t, f, true)
	who := f.caller()
	who.CredentialID = "push-channel-proof"
	who.Actor.Admin, who.Actor.Scope = false, []string{":push", f.run.Repo}
	a, _ := boundMCPApplication(t, f.svc.Bindings())
	scoped, _, _ := fixtureCaller(t, f.svc.Bindings(), who)
	a.config.Transport = channelArrivalTransport(t, f, scoped.config.Transport)
	decoder, stop := channelCommandPeer(t, a)
	defer stop()
	checkChannelRealFact(t, decoder, f, "held")
	var arrival struct {
		Params struct{ Meta map[string]string }
	}
	if err := decoder.Decode(&arrival); err != nil || arrival.Params.Meta["kind"] != "publication.failed" {
		t.Fatal("push channel failed to continue", arrival, err)
	}
}

func TestOwnAssistedNextWaitCLIMCP(t *testing.T) {
	f := newHeldStatusFixture(t)
	f.config.Pods.(*argofake.Pods).Object.Status.ContainerStatuses = nil
	a, out, diagnostic := fixture(t, f.svc.Bindings())
	want := "oberth run wait " + f.run.ID + " --until held"
	if code := a.run(t.Context(), []string{"run", "get", f.run.ID}); code != 0 || !strings.Contains(out.String(), want) {
		t.Fatal("CLI next missed holds", code, out.String(), diagnostic.String())
	}
	raw := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_get", apicontract.RunGetArgs{ID: f.run.ID})
	var run stepmodel.RunSummary
	if err := json.Unmarshal(raw, &run); err != nil || nextStepText(run.Next) != want {
		t.Fatal("MCP next missed holds", run.Next, err)
	}
	display, ok := Display("run_get", raw)
	if !ok || !strings.Contains(display, want) {
		t.Fatal("bridge display missed hold-aware next", display, ok)
	}
}
