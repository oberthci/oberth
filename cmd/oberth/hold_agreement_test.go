package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type agreementPods struct {
	*siblingStatusPods
	malformed bool
}

func (p agreementPods) Exec(ctx context.Context, q argojob.ExecRequest) error {
	if p.malformed && q.Pod == p.other.Name {
		_, err := fmt.Fprint(q.Err, "unreadable sibling receipt")
		return err
	}
	return p.siblingStatusPods.Exec(ctx, q)
}

func TestPublicHoldReadActionAgreement(t *testing.T) {
	for _, malformed := range []bool{false, true} {
		t.Run(fmt.Sprint("malformed=", malformed), func(t *testing.T) {
			seed, pods, _ := newSiblingStatusFixture(t)
			config := seed.config
			config.Pods = agreementPods{siblingStatusPods: pods, malformed: malformed}
			f := heldStatusFor(t, seed.owner, config, seed.run.ID)
			f.observe(t)
			raw := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
			h := publicAgreementHold(t, raw, string(pods.Object.UID))
			if h.Generation == 0 || h.Actionable == malformed {
				t.Fatal("MCP hold list disagrees with helper state", h)
			}
			checkPublicAgreementViews(t, f, h)
			checkPublicAgreementActions(t, f, h)
			want := 0
			if h.Actionable {
				want = 1
			}
			if pods.execs != want || pods.reruns != want {
				t.Fatal("action dispatch disagrees with read", pods.execs, pods.reruns, h)
			}
		})
	}
}

func publicAgreementHold(t *testing.T, raw []byte, uid string) model.LiveHold {
	t.Helper()
	var page apicontract.HoldPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	for _, h := range page.Holds {
		if h.PodUID == uid {
			return h
		}
	}
	t.Fatal("hold page lost the selected hold", page)
	return model.LiveHold{}
}

func checkPublicAgreementViews(t *testing.T, f *heldStatusFixture, h model.LiveHold) {
	t.Helper()
	want := "held for debugging"
	if !h.Actionable {
		want = "run is still finishing"
		if h.Detail != "sibling hold status unavailable" {
			t.Fatal("hold detail lost refusal", h)
		}
	}
	server := liveLogAPI(t, f.svc.Bindings())
	raw := heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID})
	checkAgreementRunView(t, raw, want)
	request := httptest.NewRequest("GET", "/api/runs/"+f.run.ID+"?view=dashboard", nil)
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if reply.Code != 200 {
		t.Fatal("web run read failed", reply.Code, reply.Body.String())
	}
	checkAgreementRunView(t, reply.Body.Bytes(), want)
	for _, words := range [][]string{{"run", "hold", "list", f.run.ID, "--json"}, {"run", "get", f.run.ID, "--json"}} {
		out, diagnostic, code := runAgreementCLI(t, f, words)
		if code != 0 {
			t.Fatal("CLI hold read failed", words, code, diagnostic)
		}
		if words[1] == "get" {
			checkAgreementRunView(t, []byte(out), want)
		} else {
			row := publicAgreementHold(t, []byte(out), h.PodUID)
			if row.Actionable != h.Actionable || row.Reason != h.Reason {
				t.Fatal("CLI hold flag disagrees with MCP", row, h)
			}
		}
	}
}

func checkAgreementRunView(t *testing.T, raw []byte, want string) {
	t.Helper()
	var run apicontract.RunRecord
	if err := json.Unmarshal(raw, &run); err != nil {
		t.Fatal(err)
	}
	if run.DisplayReason != want || len(run.Steps) == 0 || run.Steps[0].DisplayReason != want {
		t.Fatal("run view disagrees with hold list", string(raw))
	}
}

func runAgreementCLI(t *testing.T, f *heldStatusFixture, words []string) (string, string, int) {
	t.Helper()
	caller := f.caller()
	caller.CredentialID = "operator"
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	code := app.run(t.Context(), words)
	return out.String(), diagnostic.String(), code
}

func checkPublicAgreementActions(t *testing.T, f *heldStatusFixture, h model.LiveHold) {
	t.Helper()
	for _, words := range [][]string{
		{"run", "hold", "exec", "--id", f.run.ID, "--step", h.Step, "--argv", `["true"]`},
		{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1"},
	} {
		out, diagnostic, code := runAgreementCLI(t, f, words)
		if (code == 0) != h.Actionable || !h.Actionable && !strings.Contains(diagnostic, h.Reason) {
			t.Fatal("CLI action disagrees with read", words, h.Actionable, code, out, diagnostic)
		}
	}
}

func TestPublicClosedHoldCycleReadActionAgreement(t *testing.T) {
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	server := liveLogAPI(t, f.svc.Bindings())
	raw := heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	var page apicontract.HoldPage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Holds) != 1 {
		t.Fatal(page, err)
	}
	h := page.Holds[0]
	current, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: current.ID, Revision: current.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "abandon", NativeUID: current.Origin.NativeUID(), Generation: h.Generation}}
	if err := f.owner.c.store.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
		t.Fatal(err)
	}
	// The helper has not received a release; its unchanged held reply must not
	// override the durable closed cycle in any public read or action.
	f.observe(t)
	raw = heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	h = publicAgreementHold(t, raw, h.PodUID)
	if h.Actionable || h.Reason != "hold cycle closed" {
		t.Fatal("closed cycle advertised as actionable", h)
	}
	checkAgreementRunView(t, heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID}), "hold cycle closed")
	for _, words := range [][]string{
		{"run", "hold", "exec", "--id", f.run.ID, "--step", h.Step, "--argv", `["true"]`},
		{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1"},
		{"run", "hold", "release", "--id", f.run.ID, "--step", h.Step, "--category", "other"},
	} {
		out, diagnostic, code := runAgreementCLI(t, f, words)
		if code != 1 || !strings.Contains(diagnostic, "hold cycle closed") {
			t.Fatal("closed cycle refusal lost its cause", words, code, out, diagnostic)
		}
	}
}
