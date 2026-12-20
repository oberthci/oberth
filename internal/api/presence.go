package api

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

const presenceLimit = stateport.IssueSessionLimit
const presenceCredentialLimit = 16

// Each booked helper label owns a claim session, so both limits agree.
const sessionCredentialLimit = stateport.AgentLeaseUplinkLimit
const presenceRetention = 24 * time.Hour
const presenceOnline = 2 * time.Minute

// The stateless MCP transport has no session ID. The authenticated credential
// and peer host/vendor identify a bridge; ephemeral ports never create agents.
// These keys are private and each credential has its own entry cap.
type presenceConnection struct{ credential, host, vendor string }
type agentConnection struct {
	actor  actor.Actor
	vendor string
	last   time.Time
	calls  uint64
}
type agentPresence struct {
	registration sync.Mutex
	storage      stateport.IssueSessions
	mu           sync.Mutex
	connections  map[presenceConnection]agentConnection
	sessions     map[string]leaseConnection
	references   map[string]string
	retired      map[string]time.Time
	started      time.Time
	now          func() time.Time
}

func (p *agentPresence) call(c apicontract.Caller, peer, vendor string, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prune(now)
	if p.connections == nil {
		p.connections = map[presenceConnection]agentConnection{}
	}
	host, _, err := net.SplitHostPort(peer)
	if err != nil {
		host = peer
	}
	key := presenceConnection{c.CredentialID, host, vendor}
	v, exists := p.connections[key]
	if !exists {
		var oldest presenceConnection
		var at time.Time
		count := 0
		for k, v := range p.connections {
			if k.credential != c.CredentialID {
				continue
			}
			count++
			if at.IsZero() || v.last.Before(at) {
				oldest, at = k, v.last
			}
		}
		if count >= presenceCredentialLimit {
			delete(p.connections, oldest)
		} else if len(p.connections) >= presenceLimit {
			// A new credential cannot evict another credential's live observations.
			return
		}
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

// Online counts lifecycle sessions. Traffic remains a separate activity observation.
func (p *agentPresence) Online(a actor.Actor, now time.Time) model.AgentsOnline {
	out := model.AgentsOnline{ByVendor: map[string]int{}}
	for _, vendor := range p.LiveAgents(a, now) {
		out.Count++
		if vendor == "" {
			vendor = "other"
		}
		out.ByVendor[vendor]++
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
func presenceVendor(req rpcRequest, c apicontract.Caller) (string, bool) {
	name := clientName(req)
	if name == "" || req.Observer() {
		return "", false
	}
	if strings.EqualFold(name, "oberth") {
		if c.Actor.Kind == "agent" && !c.Actor.Admin {
			return "other", true
		}
		return "", false
	}
	return model.IssueAgentVendor(name), true
}

func clientName(req rpcRequest) string {
	var info struct{ Name string }
	_ = json.Unmarshal(req.Metadata().Meta[apicontract.ClientInfoMeta], &info)
	return info.Name
}

func presenceHost(req rpcRequest, peer string) string {
	var host string
	_ = json.Unmarshal(req.Metadata().Meta[apicontract.ClientHostMeta], &host)
	if host != "" && (model.IssueLockDisplay{Host: host}).Valid() {
		return host
	}
	return peer
}
