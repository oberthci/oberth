package stateport

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"slices"
	"strings"
	"time"
)

// EventWrite binds an observation to its durable deduplication key.
type EventWrite struct {
	Event  model.AgentEvent
	Dedupe string
}

// Events uses indexed endpoint seeks and ascending exclusive cursor scans.
type EventFilter struct {
	// Assignment targets use the authenticated uplink or its agent label
	// inside the same repository/upstream scope, even on non-own reads.
	Recipient, Agent string
	InitialHistory   bool
	Repositories     []string
	Upstreams        []string
	After, Through   int64
	Limit            int
	Actor            string
	RunIDs           []string
	Kinds            []model.EventKind
	RefsGlob         []string
	// Dedupe selects one immutable journal identity before decoding.
	Dedupe string
	// HeldStep and AtOrBefore bound repeat guidance to earlier same-step notices.
	HeldStep   *string
	AtOrBefore time.Time
}

func (f EventFilter) Valid() bool {
	if f.After < 0 || f.Through < 0 || f.Limit < 1 || f.Limit > EventPageLimit {
		return false
	}
	if max(len(f.RunIDs), len(f.Kinds), len(f.RefsGlob)) > 32 {
		return false
	}
	for _, glob := range f.RefsGlob {
		if !ValidRefGlob(glob) {
			return false
		}
	}
	for _, kind := range f.Kinds {
		if !kind.Valid() {
			return false
		}
	}
	return true
}

// Selects is shared by the durable and in-memory event query owners.
func (f EventFilter) Selects(e model.AgentEvent) bool {
	if !f.selectsNotice(e) {
		return false
	}
	if len(f.RunIDs) > 0 && !slices.Contains(f.RunIDs, e.RunID) {
		return false
	}
	if len(f.Kinds) > 0 && !slices.Contains(f.Kinds, model.EventKind(e.Kind)) {
		return false
	}
	if len(f.RefsGlob) == 0 {
		return true
	}
	for _, glob := range f.RefsGlob {
		if MatchRefGlob(glob, e.Ref) {
			return true
		}
	}
	return false
}

func (f EventFilter) selectsNotice(e model.AgentEvent) bool {
	if !f.AtOrBefore.IsZero() && e.At.After(f.AtOrBefore) {
		return false
	}
	if f.HeldStep != nil {
		var h struct{ Step *string }
		if e.Kind != string(model.EventRunHeld) || json.Unmarshal(e.Data, &h) != nil || h.Step == nil || *h.Step != *f.HeldStep {
			return false
		}
	}
	return true
}

// Action binds attribution and observation events to one durable fact.
// Events commit with the fact; callers own their kinds and payloads.
type Action struct {
	// RequireReview applies only when preparing a new promotion.
	RequireReview bool
	// IssueHead is the live ref observed for an explicit link. Nil is an
	// internal write; an empty observation cannot accept historical delivery.
	IssueHead    *ReceivedRef
	Actor        string
	IssueSession model.IssueSession
	LeaseSession string
	IssueVendor  string
	// Caller is the authenticated decision snapshot for scoped manual actions.
	// Internal fact writers omit it; storage never refreshes authority after a seal.
	Caller actor.Actor
	Reason string
	Events []EventWrite
}

func (a Action) MatchesIssueHead(issue model.Issue, head string) bool {
	return a.IssueHead == nil || a.IssueHead.Repo == issue.Repo && a.IssueHead.Ref == issue.Branch && a.IssueHead.ObjectSHA == head
}

func (a Action) AllowsIssueUpstream(upstream string) bool {
	if a.Caller.Identity == "" {
		return true
	}
	if a.Actor != a.Caller.Identity {
		return false
	}
	if upstream == "" || upstream == "global" {
		return a.Caller.Admin && len(a.Caller.Scope) == 0
	}
	return len(a.Caller.Scope) == 0 || slices.Contains(a.Caller.Scope, upstream)
}

func (a Action) installationAdmin() bool {
	return a.Actor != "" && a.Actor == a.Caller.Identity && a.Caller.Admin && len(a.Caller.Scope) == 0
}

func (a Action) AllowsIssueMove() bool {
	return a.Caller.Identity == "" || a.installationAdmin()
}

const (
	RunPageLimit   = 200
	EventPageLimit = 500
)

func (a Action) AllowsIssuePatch(upstream *string) bool {
	return upstream == nil || a.AllowsIssueMove() && a.AllowsIssueUpstream(*upstream)
}

// ScopeKeys shares indexed cursor and retention bounds for repository and upstream events.
// Canonical repositories contain slashes; upstream names cannot, so keys cannot collide.
func (f EventFilter) ScopeKeys() []string {
	if f.Repositories == nil {
		return nil
	}
	return append(slices.Clone(f.Repositories), f.Upstreams...)
}

func EventScope(v model.AgentEvent) string {
	if v.Repo != "" {
		return v.Repo
	}
	if v.Upstream == "global" {
		return ""
	}
	return v.Upstream
}

// ObserveIssue binds caller-owned events to the issue inside its mutation transaction.
func (a Action) ObserveIssue(v model.Issue) {
	for i := range a.Events {
		e := &a.Events[i].Event
		if e.Kind == string(model.EventIssueUpdated) || e.Kind == string(model.EventIssueLeased) || e.Kind == string(model.EventIssueReleased) {
			e.Repo = v.Repo
			e.Upstream = v.Upstream
			e.IssueID = v.ID
		}
	}
}

// CheckWorkHolder permits a reasoned administrator intervention in the same audit transaction.
func (a Action) CheckWorkHolder(lock *model.IssueLock, now time.Time) error {
	if a.issueLeaseOverride() {
		return nil
	}
	return lock.CheckHolder(a.IssueSession.ForActor(a.Actor), now)
}

func (a Action) LeaseEvent(v model.Issue, kind model.EventKind) []EventWrite {
	for _, w := range a.Events {
		if w.Event.Kind != string(model.EventIssueUpdated) {
			continue
		}
		w.Dedupe += ":" + string(kind)
		w.Event.Kind, w.Event.Repo, w.Event.Upstream, w.Event.IssueID = string(kind), v.Repo, v.Upstream, v.ID
		w.Event.Summary = strings.ReplaceAll(string(kind), ".", " ")
		return []EventWrite{w}
	}
	return nil
}
func (a Action) LeaseOnly(kind model.EventKind) {
	for i := range a.Events {
		if a.Events[i].Event.Kind == string(model.EventIssueUpdated) {
			a.Events[i].Event.Kind = string(kind)
			a.Events[i].Event.Summary = strings.ReplaceAll(string(kind), ".", " ")
		}
	}
}

// CanRenewLease keeps automatic renewal inside an existing transport generation.
// A different generation joins work only through an explicit claim.
func (a Action) CanRenewLease(lock *model.IssueLock) bool {
	if lock == nil || lock.EndedAt != nil {
		return false
	}
	holder := lock.HeldBy(a.IssueSession.ForActor(a.Actor))
	if a.Caller.PushOnly() {
		holder = lock.Owner == a.Actor
	}
	return holder && (a.LeaseSession == "" || a.LeaseSession == lock.SessionRef)
}

// RenewLease applies the shared holder-only renewal rule, independent of content revisions.
func (a Action) RenewLease(v *model.Issue, now time.Time) bool {
	if !a.CanRenewLease(v.Lock) {
		return false
	}
	expires := now.Add(model.IssueLeaseDuration)
	changed := !v.Lock.ExpiresAt.Equal(expires)
	if a.IssueVendor != "" && v.Lock.Vendor != a.IssueVendor {
		v.Lock.Vendor = a.IssueVendor
		changed = true
	}
	v.Lock.ExpiresAt = expires
	return changed
}

func (a Action) issueLeaseOverride() bool {
	return a.Caller.Admin && strings.TrimSpace(a.Reason) != ""
}
