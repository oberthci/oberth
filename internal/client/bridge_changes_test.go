package client

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
)

// versionedServer answers as the real server does, but names the current version.
func versionedServer(t *testing.T, version *atomic.Value, forwarded *atomic.Bool) roundTrip {
	t.Helper()
	h := server(t, fake.Bindings())
	return func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		if req.Method == listenMethod {
			forwarded.Store(true)
		}
		resp, err := handlerTransport(h).RoundTrip(r)
		if err != nil {
			return resp, err
		}
		data, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var reply struct {
			Result struct {
				Meta map[string]json.RawMessage `json:"_meta"`
			}
		}
		_ = json.Unmarshal(data, &reply)
		if info := reply.Result.Meta[serverInfoMeta]; info != nil {
			data = bytes.Replace(data, info, mustJSON(map[string]any{"name": "Oberth", "version": version.Load()}), 1)
		}
		resp.Body = io.NopCloser(bytes.NewReader(data))
		return resp, err
	}
}

func changingPeer(t *testing.T) (*bridgePeer, *atomic.Value) {
	t.Helper()
	version, forwarded := &atomic.Value{}, &atomic.Bool{}
	version.Store("S1")
	p := newBridgePeer(t, bridgeProfile(t, versionedServer(t, version, forwarded)))
	t.Cleanup(func() {
		if forwarded.Load() {
			t.Error("the bridge asked the server for a stream")
		}
	})
	return p, version
}

func (p *bridgePeer) wantFrame(what, want string) {
	p.t.Helper()
	var got, expected any
	data := p.frame()
	if json.Unmarshal(data, &got) != nil || json.Unmarshal([]byte(want), &expected) != nil || !bytes.Equal(mustJSON(got), mustJSON(expected)) {
		p.t.Fatalf("%s: got %s, want %s", what, data, want)
	}
}

// ping's answer directly follows the previous frame, so nothing was sent between.
func (p *bridgePeer) ping(id string) {
	p.t.Helper()
	p.hostSend(id, "ping", hostMeta())
	if data := p.frame(); !bytes.Contains(data, []byte(`"id":"`+id+`"`)) {
		p.t.Fatalf("%s is not the next frame: %s", id, data)
	}
}

func hostMeta() map[string]any {
	return map[string]any{"_meta": map[string]any{
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}}
}

func (p *bridgePeer) listen(id any, kinds map[string]any) {
	p.t.Helper()
	params := hostMeta()
	params["notifications"] = kinds
	p.hostSend(id, listenMethod, params)
}

const plainChange = `{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}`

func streamChange(id string) string {
	return `{"jsonrpc":"2.0","method":"notifications/tools/list_changed","params":{"_meta":{"io.modelcontextprotocol/subscriptionId":` + id + `}}}`
}

func streamAck(id, kinds string) string {
	return `{"jsonrpc":"2.0","method":"notifications/subscriptions/acknowledged","params":{"_meta":{"io.modelcontextprotocol/subscriptionId":` + id + `},"notifications":` + kinds + `}}`
}

func streamEnd(id string) string {
	return `{"jsonrpc":"2.0","id":` + id + `,"result":{"resultType":"complete","_meta":{"io.modelcontextprotocol/subscriptionId":` + id + `}}}`
}

func TestBridgeTellsInitializedHostOncePerServerVersion(t *testing.T) {
	p, version := changingPeer(t)
	initializeHost(t, p)
	p.ping("same")
	for _, next := range []string{"S2", "S3"} {
		version.Store(next)
		p.hostSend("list", "tools/list", nil)
		p.wantFrame(next, plainChange)
		if data := p.frame(); !bytes.Contains(data, []byte(`"id":"list"`)) {
			t.Fatalf("the reply is lost: %s", data)
		}
		p.ping("again")
		p.tool("call", "run_list", map[string]any{}, nil)
		if data := p.frame(); !bytes.Contains(data, []byte(`"id":"call"`)) {
			t.Fatalf("second message for one version: %s", data)
		}
	}
	// A new initialize lists everything anew, so it needs no message.
	version.Store("S4")
	initializeHost(t, p)
	p.ping("after")
}

func TestBridgeSeesANewVersionInToolAndTaskReplies(t *testing.T) {
	p, version := changingPeer(t)
	p.discover()
	p.listen("s", map[string]any{"toolsListChanged": true})
	p.wantFrame("acknowledgement", streamAck(`"s"`, `{"toolsListChanged":true}`))
	p.tool("wait", "run_wait", map[string]any{"id": "run1", "timeout_s": 600}, nil)
	var created struct{ Result struct{ TaskID string } }
	if json.Unmarshal(p.frame(), &created) != nil || created.Result.TaskID == "" {
		t.Fatal("no Task")
	}
	version.Store("S2")
	p.send("poll", "tasks/get", map[string]any{"taskId": created.Result.TaskID})
	p.wantFrame("Task reply", streamChange(`"s"`))
	if data := p.frame(); !bytes.Contains(data, []byte(`"id":"poll"`)) {
		t.Fatalf("Task reply is lost: %s", data)
	}
	version.Store("S3")
	p.tool("call", "run_list", map[string]any{}, nil)
	p.wantFrame("tool reply", streamChange(`"s"`))
	if data := p.frame(); !bytes.Contains(data, []byte(`"id":"call"`)) {
		t.Fatalf("tool reply is lost: %s", data)
	}
}

// Claude Code sends server/discover and then listens; it never initializes.
func TestBridgeStreamCarriesTheVersionChange(t *testing.T) {
	p, version := changingPeer(t)
	var discovered struct {
		Result struct{ Capabilities map[string]json.RawMessage }
	}
	if json.Unmarshal(p.discover(), &discovered) != nil || string(discovered.Result.Capabilities["tools"]) != `{"listChanged":true}` ||
		discovered.Result.Capabilities["resources"] == nil || discovered.Result.Capabilities["extensions"] == nil {
		t.Fatalf("discovery does not announce the message or lost a capability: %v", discovered.Result.Capabilities)
	}
	// Nobody listens yet, so this change is not sent, now or later.
	version.Store("S2")
	p.ping("silent")
	p.listen(7, map[string]any{"toolsListChanged": true, "promptsListChanged": true, "resourceSubscriptions": []string{"skill://oberth/oberth-ci/SKILL.md"}})
	p.wantFrame("only the served kind", streamAck("7", `{"toolsListChanged":true}`))
	p.ping("quiet")
	version.Store("S3")
	p.hostSend("next", "ping", hostMeta())
	p.wantFrame("change", streamChange("7"))
	if data := p.frame(); !bytes.Contains(data, []byte(`"id":"next"`)) {
		t.Fatalf("reply lost: %s", data)
	}
	p.ping("once")

	p.listen("new", map[string]any{"toolsListChanged": true})
	checkReplacedStream(t, p)
	version.Store("S4")
	p.hostSend("last", "ping", hostMeta())
	p.wantFrame("only the newer stream", streamChange(`"new"`))
	_ = p.frame()

	p.hostSend(nil, "notifications/cancelled", map[string]any{"requestId": "new"})
	waitNoStream(t, p)
	version.Store("S5")
	p.ping("cancelled")
}

// waitNoStream uses the duplicate check: an ID is free only when its request ended.
func waitNoStream(t *testing.T, p *bridgePeer) {
	t.Helper()
	for {
		p.listen("new", map[string]any{})
		data := p.frame()
		if bytes.Contains(data, []byte(`"code":-32600`)) {
			continue
		}
		if !bytes.Contains(data, []byte(`"notifications":{}`)) {
			t.Fatalf("unexpected frame: %s", data)
		}
		p.wantFrame("end", streamEnd(`"new"`))
		return
	}
}

func checkReplacedStream(t *testing.T, p *bridgePeer) {
	t.Helper()
	p.wantFrame("newer stream", streamAck(`"new"`, `{"toolsListChanged":true}`))
	p.wantFrame("older stream ends", streamEnd("7"))
}

func TestBridgeStreamRefusesOtherKinds(t *testing.T) {
	p, version := changingPeer(t)
	p.discover()
	p.listen("tools", map[string]any{"toolsListChanged": true})
	p.wantFrame("tools", streamAck(`"tools"`, `{"toolsListChanged":true}`))
	for i, kinds := range []map[string]any{{}, {"promptsListChanged": true, "resourcesListChanged": true}, {"toolsListChanged": false}} {
		id := string(mustJSON(i))
		p.listen(i, kinds)
		p.wantFrame("nothing served", streamAck(id, `{}`))
		p.wantFrame("ended", streamEnd(id))
	}
	version.Store("S2")
	p.hostSend("next", "ping", hostMeta())
	p.wantFrame("the open stream stays", streamChange(`"tools"`))
}

func TestBridgeStreamEndsWithTheHost(t *testing.T) {
	p, _ := changingPeer(t)
	p.discover()
	p.listen("open", map[string]any{"toolsListChanged": true})
	p.wantFrame("acknowledgement", streamAck(`"open"`, `{"toolsListChanged":true}`))
	if err := p.input.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-p.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(bridgeFixtureTimeout):
		t.Fatal("an open stream kept the bridge alive")
	}
	if data, open := <-p.frames; open {
		t.Fatalf("frame after the host's end: %s", data)
	}
}
