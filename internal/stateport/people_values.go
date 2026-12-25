package stateport

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"slices"
	"time"
)

type InvitationReservation struct {
	ID, Digest, Token string
	Until             time.Time
	Events            []EventWrite
}

type Invitation struct {
	Public model.Invitation
	Digest string
}

type Enrollment struct {
	Reservation                string
	Events                     []EventWrite
	InvitationID, Digest, SPKI string
	Record                     CertificateRecord
	Key                        Key
	Credential                 Credential
}

type IssueLockRequest struct {
	Agent           string
	Takeover        bool
	Release         bool
	SessionRef      string
	Repos, Branches []string
	ID              int64
	Owner           string
	Display         model.IssueLockDisplay
}

type IssueClose struct {
	ID, Revision int64
	WorkID       string
}

type Key struct {
	Fingerprint, Identity, Kind string
	Admin, ParkOnPush, Revoked  bool
	Scope                       []string
	RevokedAt                   *time.Time
	ExpiresAt                   time.Time
}

type Credential struct {
	Digest, Fingerprint string
	ExpiresAt           time.Time
}

// IssueScope grants upstreams or exact repository issues. Upstream-wide tasks
// require an upstream grant; Global includes installation tasks.
type IssueScope struct {
	Upstreams []string
	Global    bool
}

func (s IssueScope) IncludesIssue(upstream, repo string) bool {
	if upstream == "" || upstream == "global" {
		return s.Global
	}
	return s.Upstreams == nil || slices.Contains(s.Upstreams, upstream) || repo != "" && slices.Contains(s.Upstreams, repo)
}

// IssuePage is one page of a scope's issues, newest first, read in one
// snapshot with its totals. Counts covers every visible issue matching the
// filter's repository, kind and query; Total those matching the whole
// filter; Offset those of Total newer than the page's newest issue, or than
// its cursor when the page is empty.
type IssuePage struct {
	Suggestions     model.IssueSuggestions
	MilestoneCounts map[int64]model.IssueMilestoneCount
	LeaseAgents     map[string]model.OnlineAgent
	AgentClaims     []AgentClaim
	Workspace       *model.IssueWorkspace
	Issues          []model.Issue
	Counts          model.IssueCounts
	Total           int
	Offset          int
}

// CertificateBinding renews the uplink lifetime with its public certificate pin.
// Record replaces the key's certificate record. A non-nil Replaces commits only while the
// stored record still equals it; a renewal sets it to the record it was checked against.
type CertificateBinding struct {
	Fingerprint, SPKI string
	ExpiresAt         time.Time
	Record            CertificateRecord
	Replaces          *CertificateRecord
}

func (q IssueLockRequest) Session() model.IssueSession {
	return (model.IssueSession{Agent: q.Agent, Host: q.Display.Host}).ForActor(q.Owner)
}
func (q IssueLockRequest) Validate(a Action) error {
	if q.Owner == "" || !q.Display.Valid() || !(model.IssueSession{Agent: q.Agent, Host: q.Display.Host}).Valid() {
		return publicerr.New(publicerr.InvalidInput, "Invalid issue session label.", "Use a valid session label, short host and masked account.", nil)
	}
	if q.Takeover && !a.issueLeaseOverride() {
		return publicerr.New(publicerr.Forbidden, "Takeover needs an admin and reason.", "Ask an administrator to claim with takeover and an audit reason.", nil)
	}
	return nil
}
func (q IssueLockRequest) Lock(previous *model.IssueLock, now time.Time) *model.IssueLock {
	acquired := now
	fromPush := false
	if previous != nil && previous.HeldBy(q.Session()) && previous.SessionRef == q.SessionRef {
		acquired = previous.AcquiredAt
		fromPush = previous.FromPush && previous.Live(now)
	}
	return &model.IssueLock{FromPush: fromPush, SessionRef: q.SessionRef, Repos: q.Repos, Branches: q.Branches, Agent: q.Session().Agent, Owner: q.Owner, Host: q.Display.Host, Vendor: q.Display.Vendor, Account: q.Display.Account, AcquiredAt: acquired, ExpiresAt: now.Add(model.IssueLeaseDuration)}
}
func (q IssueLockRequest) CheckHolder(lock *model.IssueLock, now time.Time) error {
	if q.Takeover {
		return nil
	}
	return lock.CheckHolder(q.Session(), now)
}

// SessionEnds observes transport-owned lifecycle state; it never changes durable data.
type SessionEnds interface{ Ended(string) *time.Time }
type sessionEndsKey struct{}

func WithSessionEnds(ctx context.Context, ends SessionEnds) context.Context {
	return context.WithValue(ctx, sessionEndsKey{}, ends)
}
func ObserveIssueSession(ctx context.Context, lock *model.IssueLock) {
	if lock == nil || lock.SessionRef == "" {
		return
	}
	if ends, ok := ctx.Value(sessionEndsKey{}).(SessionEnds); ok && lock.EndedAt == nil {
		lock.EndedAt = ends.Ended(lock.SessionRef)
	}
	if lock.EndedAt != nil {
		lock.RunLive = false
		lock.RunID = ""
		lock.RunState = ""
		lock.SecondsLeft = 0
	}
}
