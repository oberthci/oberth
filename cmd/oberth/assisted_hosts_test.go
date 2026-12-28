package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

// The host is a stdio peer. The bridge, API, hold service, leases and audit
// store are real. No external coding agent or cluster is needed.
type assistPeer struct {
	in       *json.Encoder
	out      *json.Decoder
	meta     map[string]any
	sequence int
}

func (p *assistPeer) request(t *testing.T, method string, params map[string]any) json.RawMessage {
	t.Helper()
	p.sequence++
	if p.meta != nil {
		params["_meta"] = p.meta
	}
	if err := p.in.Encode(map[string]any{"jsonrpc": "2.0", "id": p.sequence, "method": method, "params": params}); err != nil {
		t.Fatal(err)
	}
	for {
		var raw json.RawMessage
		if err := p.out.Decode(&raw); err != nil {
			t.Fatal(method, err)
		}
		var reply struct {
			ID    int
			Error json.RawMessage
		}
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.ID == 0 {
			continue
		}
		if reply.ID != p.sequence || reply.Error != nil {
			t.Fatalf("%s: %s", method, raw)
		}
		return raw
	}
}

func (p *assistPeer) tool(t *testing.T, name string, args any, refusal bool) json.RawMessage {
	t.Helper()
	raw := p.request(t, "tools/call", map[string]any{"name": name, "arguments": args})
	data, refused, _, err := apicontract.ToolPayloadForID(raw, json.RawMessage(fmt.Sprint(p.sequence)))
	if err != nil || refused != refusal {
		t.Fatalf("%s: %s (%v)", name, raw, err)
	}
	return data
}

func assistApplication(t *testing.T, f *productionChain) application {
	t.Helper()
	c := f.status.pusher()
	c.Actor.Kind, c.Actor.Admin = "agent", false
	c.CredentialID = "hold-uplink"
	a, _, _ := fixtureAgentLeases(t, f.status.svc.Bindings(), c, f.status.owner.c.store)
	return withMCPProfile(t, a)
}

func TestAssistedHostsMCP(t *testing.T) {
	for _, host := range []string{"Claude Code", "codex", "antigravity-client"} {
		t.Run(host, func(t *testing.T) { checkAssistedHost(t, host) })
	}
}

func checkAssistedHost(t *testing.T, host string) {
	t.Helper()
	t.Setenv("OBERTH_AGENT", "worker")
	f, helper := productionHoldChain(t, true, "inline")
	f.status.observe(t)
	var p assistPeer
	p.in, p.out = mcpPeer(t, assistApplication(t, f), []string{"mcp", "--profile", "pinned"})
	info := map[string]any{"name": host, "version": "fixture"}
	if host == "codex" {
		p.request(t, "initialize", map[string]any{"protocolVersion": "2025-11-25", "clientInfo": info, "capabilities": map[string]any{}})
		if err := p.in.Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
			t.Fatal(err)
		}
	} else {
		p.meta = map[string]any{apicontract.ProtocolVersionMeta: apicontract.ProtocolVersion, apicontract.ClientInfoMeta: info, apicontract.ClientCapabilitiesMeta: map[string]any{}}
		p.request(t, "server/discover", map[string]any{})
		if host == "antigravity-client" {
			p.meta["antigravity.google/conversation_id"] = "00000000-1111-2222-3333-444444444444"
		}
	}
	var page apicontract.HoldPage
	id := f.status.run.ID
	decodeInlineMCP(t, p.tool(t, "run_hold_list", apicontract.RunHoldListArgs{ID: id}, false), &page)
	if len(page.Holds) != 1 || !page.Holds[0].Actionable {
		t.Fatal("missing hold", page)
	}
	h := page.Holds[0]
	p.tool(t, "run_hold_claim", map[string]any{"id": id, "step": h.Step, "pod_uid": "", "hold_generation": h.Generation}, true)
	p.tool(t, "run_hold_claim", apicontract.RunHoldClaimArgs{ID: id, Step: h.Step, PodUID: new(h.PodUID), HoldGeneration: h.Generation}, false)
	p.tool(t, "run_hold_exec", apicontract.RunHoldExecArgs{ID: id, Step: h.Step, Argv: []string{"true"}}, false)
	data := p.tool(t, "run_patch", apicontract.RunPatchArgs{ID: id, Step: h.Step}, false)
	digest := checkInlineMCPPatch(t, data, *f.status.run.CommitSHA, h.Generation)
	p.tool(t, "run_resume", apicontract.RunResumeArgs{ID: id, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation}, false)
	f.checkCheckpoint(t, h.Generation, digest)
	if helper.execs != 1 || helper.reruns != 1 || helper.Deletes != 0 {
		t.Fatal("wrong native dispatch count")
	}
}

func TestChannelReplySurvivesRebookingAndRecordsOneNote(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "claude")
	f, helper := productionHoldChain(t, true, "inline")
	f.status.observe(t)
	h := channelCurrentNotice(t, f.status)
	if err := f.status.svc.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	in, out, stop := channelCommandConnection(t, assistApplication(t, f))
	defer stop()
	var notice struct {
		Method string
		Params struct{ Meta map[string]string }
	}
	if err := out.Decode(&notice); err != nil || notice.Method != "notifications/claude/channel" || notice.Params.Meta["reply_tool"] != "channel_reply" {
		t.Fatal(notice, err)
	}
	m := notice.Params.Meta
	p := assistPeer{in: in, out: out, sequence: 1}
	q := apicontract.RunHoldClaimArgs{ID: m["run"], Step: m["step"], PodUID: new("stale"), HoldGeneration: h.Generation, Note: "checking generator"}
	if raw := p.tool(t, "channel_reply", q, true); !strings.Contains(string(raw), "hold pod changed") {
		t.Fatal(string(raw))
	}
	db := f.status.owner.c.store
	endAgentLeases(t, db)
	q.PodUID = new(m["pod_uid"])
	var result apicontract.RunHoldClaimResult
	decodeInlineMCP(t, p.tool(t, "channel_reply", q, false), &result)
	if result.End.IsZero() {
		t.Fatal("missing acknowledgement")
	}
	if helper.execs != 0 || helper.reruns != 0 {
		t.Fatal("reply dispatched the held step")
	}
	checkChannelClaimAudit(t, f)
	checkChannelClaimNote(t, f, q)
}

func checkChannelClaimAudit(t *testing.T, f *productionChain) {
	t.Helper()
	leases, err := f.status.owner.c.store.LiveAgentLeases(t.Context(), fake.NewClock().Now())
	if err != nil || len(leases) != 1 || leases[0].Source != "channel" {
		t.Fatal("reply lost the channel lease", err)
	}
	rows := holdLeaseRows(t, f)
	if len(rows) != 1 || rows[0].operation != "claim" || rows[0].lease.ID != leases[0].ID {
		t.Fatal(rows)
	}
}

func checkChannelClaimNote(t *testing.T, f *productionChain, q apicontract.RunHoldClaimArgs) {
	t.Helper()
	call, err := f.status.svc.PrepareRunHoldList(t.Context(), f.status.pusher(), apicontract.RunHoldListArgs{ID: q.ID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	if err != nil || len(page.Holds) != 1 {
		t.Fatal(err)
	}
	for _, part := range page.Holds[0].Participants {
		if part.Note == q.Note && part.Label == "claude" {
			return
		}
	}
	t.Fatal("reply missing from hold participants", page.Holds[0].Participants)
}
