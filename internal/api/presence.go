package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

const presenceLimit = 1024
const presenceCredentialLimit = 16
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
	mu          sync.Mutex
	connections map[presenceConnection]agentConnection
	sessions    map[string]leaseConnection
	started     time.Time
	now         func() time.Time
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
	var info struct{ Name string }
	_ = json.Unmarshal(req.Metadata().Meta[apicontract.ClientInfoMeta], &info)
	if info.Name == "" || strings.EqualFold(info.Name, "oberth-web") {
		return "", false
	}
	if strings.EqualFold(info.Name, "oberth") {
		if c.Actor.Kind == "agent" && !c.Actor.Admin {
			return "other", true
		}
		return "", false
	}
	return model.IssueAgentVendor(info.Name), true
}

func presenceHost(req rpcRequest, peer string) string {
	var host string
	_ = json.Unmarshal(req.Metadata().Meta[apicontract.ClientHostMeta], &host)
	if host != "" && (model.IssueLockDisplay{Host: host}).Valid() {
		return host
	}
	return peer
}

type leaseConnection struct {
	actor      actor.Actor
	credential string
	label      model.IssueSession
	vendor     string
	ended      *time.Time
	last       time.Time
}

// The optional lifecycle extension is credential bound; its labels confer no authority.
func (p *agentPresence) session(req rpcRequest, c apicontract.Caller, now time.Time) string {
	id, label := leaseSessionLabel(req, c.Actor.Identity)
	if id == "" {
		return ""
	}
	digest := sha256.Sum256([]byte(c.CredentialID + "\x00" + label.Key() + "\x00" + id))
	key := hex.EncodeToString(digest[:])
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sessions == nil {
		p.sessions = map[string]leaseConnection{}
	}
	p.expireSessions(now)
	v, ok := p.sessions[key]
	if !ok {
		if !p.sessionRoom(c.CredentialID, now) {
			return ""
		}
		v = leaseConnection{credential: c.CredentialID, actor: c.Actor.Clone(), label: label, vendor: c.AgentVendor}
	}
	v.actor, v.last = c.Actor.Clone(), now
	if req.Method == apicontract.SessionEndMethod && len(req.ID) == 0 && v.ended == nil {
		v.ended = &now
	}
	p.sessions[key] = v
	return key
}

func (p *agentPresence) Ended(ref string) *time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expireSessions(p.now())
	if v, ok := p.sessions[ref]; ok {
		return v.ended
	}
	// Until a bridge reconnects, an unknown session is observed as ended.
	at := p.started
	return &at
}
func (p *agentPresence) LiveAgents(a actor.Actor, now time.Time) map[string]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expireSessions(now)
	out := map[string]string{}
	for _, v := range p.sessions {
		if v.ended == nil && presenceOverlap(a, v.actor) {
			out[v.label.Key()] = v.vendor
		}
	}
	return out
}

func (p *agentPresence) expireSessions(now time.Time) {
	for key, v := range p.sessions {
		end := v.last.Add(model.IssueLeaseDuration)
		if v.ended == nil && !now.Before(end) {
			v.ended = &end
			p.sessions[key] = v
		}
	}
}

func (p *agentPresence) sessionRoom(credential string, now time.Time) bool {
	p.expireSessions(now)
	for k, old := range p.sessions {
		if old.ended != nil && !now.Before(old.ended.Add(presenceRetention)) {
			delete(p.sessions, k)
		}
	}
	n := 0
	oldestKey := ""
	var oldest time.Time
	for key, old := range p.sessions {
		if old.ended == nil {
			if old.credential == credential {
				n++
			}
		} else if oldestKey == "" || old.ended.Before(oldest) {
			oldestKey, oldest = key, *old.ended
		}
	}
	if n >= presenceCredentialLimit {
		return false
	}
	if len(p.sessions) >= presenceLimit {
		if oldestKey == "" {
			return false
		}
		delete(p.sessions, oldestKey)
	}

	return n < presenceCredentialLimit
}
func leaseSessionLabel(req rpcRequest, identity string) (string, model.IssueSession) {
	var id, agent, host string
	_ = json.Unmarshal(req.Metadata().Meta[apicontract.LeaseSessionMeta], &id)
	_ = json.Unmarshal(req.Metadata().Meta[apicontract.ClientAgentMeta], &agent)
	_ = json.Unmarshal(req.Metadata().Meta[apicontract.ClientHostMeta], &host)
	label := model.IssueSession{Agent: agent, Host: host}
	if !validLeaseSessionID(id) || !label.Valid() {
		return "", label
	}
	return id, label.ForActor(identity)
}
func validLeaseSessionID(id string) bool {
	if len(id) < 16 || len(id) > 64 {
		return false
	}
	for _, ch := range id {
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9', ch == '_', ch == '-':
		default:
			return false
		}
	}
	return true
}
