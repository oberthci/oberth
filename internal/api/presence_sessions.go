package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Activity writes are coalesced per credential-bound agent session.
const sessionActivityInterval = time.Minute

type leaseConnection struct {
	stateport.IssueSessionRecord
	action *model.AgentAction
}

type sessionWrite struct {
	key          string
	value        leaseConnection
	forgotten    []string
	persist      bool
	previousLast time.Time
}

// The optional lifecycle extension is credential bound; its labels confer no authority.
func (p *agentPresence) session(ctx context.Context, req rpcRequest, c apicontract.Caller, now time.Time) (string, error) {
	p.registration.Lock()
	defer p.registration.Unlock()
	if sessionEnding(req) && c.AgentLease.ID != "" && c.AgentLease.Bridge == "" {
		return "", p.endBridgeSessions(ctx, c, now)
	}
	write := p.prepareSession(req, c, now)
	return write.value.Ref, p.saveSession(ctx, write)
}

func (p *agentPresence) saveSession(ctx context.Context, write sessionWrite) error {
	if write.key == "" {
		return nil
	}
	// Store transactions observe leases through Ended; never hold p.mu over I/O.
	if p.storage != nil && write.persist {
		if err := p.storage.SaveIssueSession(ctx, write.key, write.value.IssueSessionRecord, write.forgotten); err != nil {
			p.undoRefresh(write)
			return err
		}
	}
	p.commitSession(write)
	return nil
}

// Close every claim session under this credential and bridge, including
// children whose shorter access lease has already expired.
func (p *agentPresence) endBridgeSessions(ctx context.Context, c apicontract.Caller, now time.Time) error {
	p.mu.Lock()
	p.expireSessions(now)
	var closing []sessionWrite
	for key, v := range p.sessions {
		if v.Ended != nil || v.Credential != c.CredentialID ||
			(key != issueSessionKey(c.CredentialID, v.Label, c.AgentLease.Session) && v.BridgeSession != c.AgentLease.Session) {
			continue
		}
		v.Ended, v.Last = &now, now
		closing = append(closing, sessionWrite{key: key, value: v, persist: true})
	}
	p.mu.Unlock()
	for _, write := range closing {
		if err := p.saveSession(ctx, write); err != nil {
			return err
		}
	}
	return nil
}

func issueSessionKey(credential string, label model.IssueSession, session string) string {
	digest := sha256.Sum256([]byte(credential + "\x00" + label.Key() + "\x00" + session))
	return hex.EncodeToString(digest[:])
}

func sessionEnding(req rpcRequest) bool {
	return req.Method == apicontract.SessionEndMethod && len(req.ID) == 0
}

func (p *agentPresence) prepareSession(req rpcRequest, c apicontract.Caller, now time.Time) sessionWrite {
	id, label := requestSessionLabel(req, c)
	if id == "" {
		return sessionWrite{}
	}
	key := issueSessionKey(c.CredentialID, label, id)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sessions == nil {
		p.sessions = map[string]leaseConnection{}
	}
	p.expireSessions(now)
	v, ok := p.sessions[key]
	if sessionEnding(req) {
		if !ok {
			return sessionWrite{}
		}
		if v.Ended == nil {
			v.Ended, v.Last = &now, now
		}
		return sessionWrite{key: key, value: v, persist: true}
	}
	write := sessionWrite{key: key}
	if !ok || v.Ended != nil {
		var room bool
		write.forgotten, room = p.sessionRemovals(c.CredentialID, now, false)
		if !room {
			// An unknown reference ends claims without allocating a session.
			// Keep it stable so repeated requests from one session share it.
			return sessionWrite{value: leaseConnection{IssueSessionRecord: stateport.IssueSessionRecord{Ref: key}}}
		}
		v = leaseConnection{IssueSessionRecord: stateport.IssueSessionRecord{Ref: rand.Text(), Credential: c.CredentialID, Actor: c.Actor.Clone(), Label: label, Vendor: c.AgentVendor}}
	} else {
		// Readers can observe idle expiry while storage holds its writer slot.
		write.previousLast = v.Last
		v.Last = now
		p.sessions[key] = v
	}
	write.persist = v.checkpoint(now)
	v.Actor, v.Last = c.Actor.Clone(), now
	write.persist = v.bindBridge(c.AgentLease, id) || write.persist
	write.value = v
	return write
}

// Registration still excludes other writers. Undo only a provisional refresh,
// including any idle end a reader derived from it during I/O.
func (p *agentPresence) undoRefresh(write sessionWrite) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v, ok := p.sessions[write.key]
	if !ok || v.Ref != write.value.Ref || write.value.Ended != nil {
		return
	}
	v.Last, v.Ended = write.previousLast, nil
	p.sessions[write.key] = v
}

// checkpoint covers coalesced calls until the next activity write is due.
func (v *leaseConnection) checkpoint(now time.Time) bool {
	if now.Before(v.ActiveThrough) {
		return false
	}
	v.ActiveThrough = now.Add(sessionActivityInterval)
	return true
}

func (p *agentPresence) sessionRemovals(credential string, now time.Time, activityOnly bool) ([]string, bool) {
	next := agentPresence{sessions: maps.Clone(p.sessions)}
	if !next.sessionRoom(credential, now, activityOnly) {
		return nil, false
	}
	var forgotten []string
	for old := range p.sessions {
		if _, ok := next.sessions[old]; !ok {
			forgotten = append(forgotten, old)
		}
	}
	return forgotten, true
}

func (p *agentPresence) commitSession(write sessionWrite) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, key := range write.forgotten {
		p.rememberSessionEnd(p.sessions[key])
		delete(p.sessions, key)
	}
	old, ok := p.sessions[write.key]
	if !ok || old.Ref != write.value.Ref {
		p.rememberSessionEnd(old)
		p.references = nil
	}
	if old.Ref == write.value.Ref && old.Ended != nil && write.value.Ended == nil {
		write.value.Ended = old.Ended
	}
	if old.Ref == write.value.Ref && old.action != nil && (write.value.action == nil || old.action.At.After(write.value.action.At)) {
		write.value.action = old.action
	}
	p.sessions[write.key] = write.value
}

// Durable leases retain retired ends in storage. This bounded observation cache
// also keeps in-flight readers from falling back to startup during replacement.
func (p *agentPresence) rememberSessionEnd(v leaseConnection) {
	if v.Ref == "" || v.Ended == nil {
		return
	}
	if p.retired == nil {
		p.retired = map[string]time.Time{}
	}
	if len(p.retired) >= presenceLimit {
		var oldest string
		for ref, end := range p.retired {
			if oldest == "" || end.Before(p.retired[oldest]) {
				oldest = ref
			}
		}
		delete(p.retired, oldest)
	}
	p.retired[v.Ref] = *v.Ended
}

func (p *agentPresence) Ended(ref string) *time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expireSessions(p.now())
	if p.references == nil {
		p.references = make(map[string]string, len(p.sessions))
		for key, v := range p.sessions {
			p.references[v.Ref] = key
		}
	}
	if at, ok := p.retired[ref]; ok {
		return &at
	}
	if key, ok := p.references[ref]; ok {
		if v, exists := p.sessions[key]; exists && v.Ref == ref {
			return v.Ended
		}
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
		if v.Ended == nil && presenceOverlap(a, v.Actor) {
			out[v.Label.Key()] = v.Vendor
		}
	}
	return out
}

func (p *agentPresence) expireSessions(now time.Time) {
	for key, v := range p.sessions {
		end := v.IdleEnd()
		if v.Ended == nil && !now.Before(end) {
			v.Ended = &end
			p.sessions[key] = v
		}
	}
}

func (p *agentPresence) sessionRoom(credential string, now time.Time, activityOnly bool) bool {
	p.expireSessions(now)
	for k, old := range p.sessions {
		if old.Ended != nil && old.removable(activityOnly) && !now.Before(old.Ended.Add(presenceRetention)) {
			delete(p.sessions, k)
		}
	}
	n, oldestKey := p.sessionUsage(credential, activityOnly)
	if n >= sessionCredentialLimit {
		return false
	}
	if len(p.sessions) >= presenceLimit {
		if oldestKey == "" {
			return false
		}
		delete(p.sessions, oldestKey)
	}

	return n < sessionCredentialLimit
}
func (v leaseConnection) removable(activityOnly bool) bool {
	return !activityOnly || v.Ref == ""
}

func (p *agentPresence) sessionUsage(credential string, activityOnly bool) (int, string) {
	n := 0
	oldestKey := ""
	var oldest time.Time
	for key, old := range p.sessions {
		if old.Ended == nil {
			if old.Credential == credential {
				n++
			}
		} else if old.removable(activityOnly) && (oldestKey == "" || old.Ended.Before(oldest)) {
			oldestKey, oldest = key, *old.Ended
		}
	}
	return n, oldestKey
}

func leaseSessionLabel(req rpcRequest, identity string) (string, model.IssueSession) {
	var id, agent, host string
	_ = json.Unmarshal(req.Metadata().Meta[apicontract.LeaseSessionMeta], &id)
	if conversation := conversationSession(req); conversation != "" {
		id = conversation
	}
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

// A conversation names a session only inside the authenticated credential,
// lease label and bridge. It cannot select an actor, grant, or agent lease.
func conversationSession(req rpcRequest) string {
	if req.Method != "tools/call" {
		return ""
	}
	meta := req.Metadata().Meta
	for _, key := range []string{"antigravity.google/root_conversation_id", "antigravity.google/conversation_id"} {
		var id string
		if json.Unmarshal(meta[key], &id) == nil && validLeaseSessionID(id) {
			return id
		}
	}
	return ""
}

func requestSessionLabel(req rpcRequest, c apicontract.Caller) (string, model.IssueSession) {
	id, label := leaseSessionLabel(req, c.Actor.Identity)
	if c.AgentLease.ID != "" && (id != "" || sessionEnding(req)) {
		id, label = c.AgentLease.Session, c.AgentLease.Label
		// A bridge names conversations only under its own lease session.
		if conversation := conversationSession(req); id != "" && conversation != "" {
			id += "/" + conversation
		}
	}
	return id, label
}

func (v *leaseConnection) bindBridge(lease stateport.AgentLease, id string) bool {
	if lease.ID == "" || id == lease.Session {
		return false
	}
	changed := v.BridgeSession != lease.Session
	v.BridgeSession = lease.Session
	return changed
}
