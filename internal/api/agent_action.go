package api

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// ObservePush records only the operation after the receive path authenticates it.
func (s *Server) ObservePush(a actor.Actor, agent, host string) {
	if agent == "" || !(model.IssueSession{Agent: agent, Host: host}).Valid() {
		return
	}
	s.presence.action(apicontract.Caller{Actor: a, CredentialID: a.Fingerprint, Agent: agent, Host: host}, "git push", s.config.Runtime.Now())
}

func (p *agentPresence) action(c apicontract.Caller, operation string, now time.Time) {
	if c.Agent == "" || operation == "" {
		return
	}
	// Share the allocation boundary with durable session registration.
	p.registration.Lock()
	defer p.registration.Unlock()
	label := (model.IssueSession{Agent: c.Agent, Host: c.Host}).ForActor(c.Actor.Identity)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expireSessions(now)
	found := false
	for key, v := range p.sessions {
		if v.Label != label || !slices.Equal(v.Actor.Scope, c.Actor.Scope) {
			continue
		}
		if v.action != nil && v.action.At.After(now) {
			found = true
			continue
		}
		v.action = &model.AgentAction{Operation: operation, At: now}
		if v.Ref == "" {
			v.Last, v.Ended = now, &now
			v.Actor = c.Actor.Clone()
		}
		p.sessions[key] = v
		found = true
	}
	if found {
		return
	}
	p.standaloneAction(c, label, operation, now)
}

func (p *agentPresence) standaloneAction(c apicontract.Caller, label model.IssueSession, operation string, now time.Time) {
	// CLI and pushes have activity but do not open MCP connections or durable leases.
	forgotten, room := p.sessionRemovals(c.CredentialID, now, true)
	if !room {
		return
	}
	// Durable records remain indexed until prepare/save/commit retires them.
	for _, key := range forgotten {
		delete(p.sessions, key)
	}
	if p.sessions == nil {
		p.sessions = map[string]leaseConnection{}
	}
	digest := sha256.Sum256([]byte(c.CredentialID + "\x00" + label.Key() + "\x00activity"))
	p.sessions[hex.EncodeToString(digest[:])] = leaseConnection{
		IssueSessionRecord: stateport.IssueSessionRecord{Actor: c.Actor.Clone(), Credential: c.CredentialID, Label: label, Last: now, Ended: &now},
		action:             &model.AgentAction{Operation: operation, At: now},
	}
}

// ObserveAgents adds memory observations only to the caller's scoped claim roster.
func (p *agentPresence) ObserveAgents(a actor.Actor, now time.Time, rows map[string]model.OnlineAgent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expireSessions(now)
	through := goneRows(rows)
	for _, v := range p.sessions {
		if !presenceOverlap(a, v.Actor) {
			continue
		}
		for _, key := range v.rowKeys(through) {
			if row, ok := rows[key]; ok {
				rows[key] = v.observe(row)
			}
		}
	}
}

// goneRows marks every row gone until a connection shows otherwise, and maps
// each connection ref to the rows whose claims were taken through it.
func goneRows(rows map[string]model.OnlineAgent) map[string][]string {
	through := map[string][]string{}
	for key, row := range rows {
		row.State = "gone"
		rows[key] = row
		for _, ref := range row.SessionRefs {
			through[ref] = append(through[ref], key)
		}
	}
	return through
}

// rowKeys names the rows a connection belongs to: by its label, or by the
// connection their claims were taken through, since helpers on one bridge name
// their own labels (#2614).
func (v leaseConnection) rowKeys(through map[string][]string) []string {
	var keys []string
	if v.Ref != "" {
		keys = through[v.Ref]
	}
	if key := v.Label.AgentKey(); !slices.Contains(keys, key) {
		keys = append(slices.Clip(keys), key)
	}
	return keys
}

func (v leaseConnection) observe(row model.OnlineAgent) model.OnlineAgent {
	if v.Ended == nil {
		row.State = "connected"
	}
	if v.action != nil && (row.LastAction == nil || row.LastAction.At.Before(v.action.At)) {
		row.LastAction = v.action
	}
	return row
}
