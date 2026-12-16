package api

import (
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"time"
)

func TestIssueLeaseGracefulSessionChurnRetainsCapacity(t *testing.T) {
	for _, global := range []bool{false, true} {
		t.Run(map[bool]string{false: "credential", true: "global"}[global], func(t *testing.T) {
			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			p := agentPresence{started: now, now: func() time.Time { return now }}
			c := presenceCaller("holder", "origin")
			for i := range presenceLimit + 32 {
				if global {
					c.CredentialID = fmt.Sprint(i)
				}
				req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(fmt.Sprintf(`{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-%04d","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`, i))}
				ref := p.testSession(t, req, c, now.Add(time.Duration(i)*time.Minute))
				if ref == "" {
					t.Fatalf("graceful restart %d lost lifecycle; retained=%d", i+1, len(p.sessions))
				}
				req.Method = apicontract.SessionEndMethod
				req.ID = nil
				p.testSession(t, req, c, now.Add(time.Duration(i)*time.Minute+time.Second))
				if p.Ended(ref) == nil {
					t.Fatal("graceful close not retained")
				}
				if len(p.sessions) > presenceLimit {
					t.Fatal("session memory unbounded", len(p.sessions))
				}
			}
		})
	}
}

func TestIssueLeaseChurnPreservesLiveCapsAndEnds(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, global := range []bool{false, true} {
		p := agentPresence{started: now, now: func() time.Time { return now }, sessions: map[string]leaseConnection{}}
		cap := presenceCredentialLimit
		if global {
			cap = presenceLimit
		}
		for i := range cap {
			credential := "holder"
			if global {
				credential = fmt.Sprint(i)
			}
			p.sessions[fmt.Sprint(i)] = leaseConnection{IssueSessionRecord: stateport.IssueSessionRecord{Credential: credential, Last: now}}
		}
		if p.sessionRoom("holder", now, false) {
			t.Fatal("live cap lost", global)
		}
		end := now.Add(time.Minute)
		p.sessions["0"] = leaseConnection{IssueSessionRecord: stateport.IssueSessionRecord{Credential: "holder", Ended: &end}}
		if !p.sessionRoom("holder", end, false) {
			t.Fatal("closed slot not reclaimed", global)
		}
		if p.Ended("0") == nil {
			t.Fatal("evicted old lease revived")
		}
		p.sessionRoom("other", end.Add(presenceRetention), false)
		if _, ok := p.sessions["0"]; ok {
			t.Fatal("expired tombstone retained")
		}
	}
}

func TestIssueLeaseReclaimedSessionCannotReviveOldReference(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := agentPresence{started: now, now: func() time.Time { return now }}
	c := presenceCaller("holder", "origin")
	req := rpcRequest{Method: "tools/call", ID: json.RawMessage(`1`), Params: json.RawMessage(`{"_meta":{"io.oberth/leaseSession":"reused-bridge-0001","io.oberth/agent":"lane","io.oberth/clientHost":"node"}}`)}
	old := p.testSession(t, req, c, now)
	req.Method = apicontract.SessionEndMethod
	req.ID = nil
	p.testSession(t, req, c, now)
	p.sessionRoom("other", now.Add(presenceRetention), false)
	req.Method = "tools/call"
	req.ID = json.RawMessage(`1`)
	fresh := p.testSession(t, req, c, now.Add(presenceRetention))
	if fresh == old || p.Ended(old) == nil || p.Ended(fresh) != nil {
		t.Fatal("reclaimed transport revived old lease", fresh == old)
	}
	restarted := agentPresence{sessions: p.sessions, started: now.Add(presenceRetention), now: func() time.Time { return now.Add(presenceRetention) }}
	if ref := restarted.testSession(t, req, c, now.Add(presenceRetention)); ref != fresh || restarted.Ended(fresh) != nil {
		t.Fatal("process restart lost reconnected reference")
	}
}
