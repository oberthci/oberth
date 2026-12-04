package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

const presenceLimit = 1024
const presenceRetention = 24 * time.Hour
const presenceOnline = 2 * time.Minute

// The stateless MCP transport has no session ID. The authenticated credential
// and HTTP peer identify a connection; neither key is exposed in observations.
type presenceConnection struct{ credential, peer string }
type agentConnection struct {
	actor  actor.Actor
	vendor string
	last   time.Time
	calls  uint64
}
type agentPresence struct {
	mu          sync.Mutex
	connections map[presenceConnection]agentConnection
}

func (p *agentPresence) call(c apicontract.Caller, peer, vendor string, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prune(now)
	if p.connections == nil {
		p.connections = map[presenceConnection]agentConnection{}
	}
	key := presenceConnection{c.CredentialID, peer}
	v, exists := p.connections[key]
	if !exists && len(p.connections) >= presenceLimit {
		var oldest presenceConnection
		var at time.Time
		for k, v := range p.connections {
			if at.IsZero() || v.last.Before(at) {
				oldest, at = k, v.last
			}
		}
		delete(p.connections, oldest)
	}
	v.actor, v.vendor, v.last = c.Actor.Clone(), vendor, now
	v.calls++
	p.connections[key] = v
}

func (p *agentPresence) prune(now time.Time) {
	for k, v := range p.connections {
		if !now.Before(v.last.Add(presenceRetention)) {
			delete(p.connections, k)
		}
	}
}

func (p *agentPresence) Online(a actor.Actor, now time.Time) model.AgentsOnline {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prune(now)
	out := model.AgentsOnline{ByVendor: map[string]int{}, ByActor: map[string]int{}}
	for _, v := range p.connections {
		if !now.Before(v.last.Add(presenceOnline)) || !presenceOverlap(a, v.actor) {
			continue
		}
		out.Count++
		if v.vendor != "" {
			out.ByVendor[v.vendor]++
		} else {
			out.ByActor[v.actor.Identity]++
		}
	}
	return out
}

func (p *agentPresence) LastCall(a actor.Actor, owner, repo string, now time.Time) *model.IssueActivity {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prune(now)
	var latest agentConnection
	for _, v := range p.connections {
		if v.actor.Identity != owner || !presenceOverlap(a, v.actor) || repo != "" && (!a.CanTouchRepository(repo) || !v.actor.CanTouchRepository(repo)) {
			continue
		}
		if v.last.After(latest.last) {
			latest = v
		}
	}
	if latest.last.IsZero() {
		return nil
	}
	status := "offline"
	if now.Before(latest.last.Add(presenceOnline)) {
		status = "online"
	}
	age := max(time.Duration(0), now.Sub(latest.last)).Truncate(time.Second)
	return &model.IssueActivity{Time: latest.last, Kind: "mcp", Summary: fmt.Sprintf("last call %s ago", age), Status: status, Actor: latest.actor.Identity, Calls: latest.calls}
}

func presenceOverlap(a, b actor.Actor) bool {
	if len(a.Scope) == 0 || len(b.Scope) == 0 {
		return true
	}
	for _, x := range a.Scope {
		for _, y := range b.Scope {
			if x == y || presenceUpstream(x, y) || presenceUpstream(y, x) {
				return true
			}
		}
	}
	return false
}

func presenceUpstream(upstream, repo string) bool {
	return !strings.Contains(upstream, "/") && strings.HasPrefix(repo, upstream+"/")
}

// Only known vendor names are echoed; arbitrary clientInfo stays private.
func presenceVendor(req rpcRequest) (string, bool) {
	var info struct{ Name string }
	_ = json.Unmarshal(req.Metadata().Meta[apicontract.ClientInfoMeta], &info)
	switch strings.ToLower(info.Name) {
	case "oberth-web":
		return "", false
	case "claude", "claude-code", "claude code":
		return "claude", true
	case "codex", "chatgpt", "openai-codex":
		return "chatgpt", true
	case "gemini", "gemini-cli":
		return "gemini", true
	default:
		return "", true
	}
}
