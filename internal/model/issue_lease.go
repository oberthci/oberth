package model

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

const IssueLeaseDuration = time.Hour

// IssueSession binds caller-declared labels to the authenticated owner.
type IssueSession struct{ Owner, Agent, Host string }

var issueAgentPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,23}$`)

func (s IssueSession) Valid() bool {
	return (s.Agent == "" || issueAgentPattern.MatchString(s.Agent)) && (IssueLockDisplay{Host: s.Host}).Valid()
}
func (s IssueSession) ForActor(actor string) IssueSession {
	s.Owner = actor
	if s.Agent == "" {
		s.Agent = actor
	}
	return s
}
func (s IssueSession) Key() string { return s.Owner + "\x00" + s.Agent + "\x00" + s.Host }
func (l IssueLock) Session() IssueSession {
	return IssueSession{Owner: l.Owner, Agent: l.Agent, Host: l.Host}
}

// RenewedAt derives the last base-lease renewal from its fixed duration.
func (l IssueLock) RenewedAt() time.Time { return l.ExpiresAt.Add(-IssueLeaseDuration) }

func (l IssueLock) HeldBy(s IssueSession) bool { return l.Session() == s }
func (l IssueLock) Live(now time.Time) bool {
	return l.EndedAt == nil && (now.Before(l.ExpiresAt) || l.RunLive)
}

// LiveIssueLeaseAgents uses each session's most recently acquired live claim.
// Higher issue IDs break timestamp ties, independently of map iteration order.
func LiveIssueLeaseAgents(work map[int64]IssueLock, now time.Time) map[string]string {
	out := map[string]string{}
	chosen := map[string]int64{}
	for id, lock := range work {
		if !lock.Live(now) {
			continue
		}
		key := lock.Session().Key()
		previous, ok := chosen[key]
		at := work[previous].AcquiredAt
		if !ok || lock.AcquiredAt.After(at) || lock.AcquiredAt.Equal(at) && id > previous {
			chosen[key], out[key] = id, lock.Vendor
		}
	}
	return out
}

func (l IssueLock) Remaining(now time.Time) int64 {
	if l.EndedAt != nil {
		return 0
	}
	return int64((max(time.Duration(0), l.ExpiresAt.Sub(now)) + time.Second - 1) / time.Second)
}
func (l *IssueLock) CheckHolder(session IssueSession, now time.Time) error {
	if l != nil && l.Live(now) && !l.HeldBy(session) {
		return l.Conflict(now)
	}
	return nil
}
func (l IssueLock) Conflict(now time.Time) error {
	minutes := max(0, int(l.ExpiresAt.Sub(now).Minutes()+0.999))
	reason := fmt.Sprintf("held by %s for %dm", l.Agent, minutes)
	if l.RunLive && minutes == 0 {
		reason = "held by " + l.Agent + " (run)"
	}
	if publicerr.CheckMessage(reason, 40) != nil {
		reason = "Issue work lease held."
	}
	p := publicerr.New(publicerr.Conflict, reason, "Wait for the lease to expire, or ask an administrator to take over with a reason.", nil)
	p.Detail = fmt.Sprintf("Holder: %s@%s. Next: issue_get to read the lease and linked run; then issue_lock to renew or claim it.", l.Agent, l.Host)
	return p
}

// IssueLeaseRun is only the evidence needed for lease liveness, not a new run status.
type IssueLeaseRun struct {
	ID, Repo, Ref, Actor, Trigger, State, Step string
	ActivityAt                                 time.Time
	CreatedAt                                  time.Time
}

func (r IssueLeaseRun) Keeps(v Issue) bool {
	if !r.leaseEvidence(v.Lock) {
		return false
	}
	return r.mapsIssue(v)
}
func (r IssueLeaseRun) leaseEvidence(lock *IssueLock) bool {
	return lock != nil && lock.EndedAt == nil && r.Actor == lock.Owner && r.Trigger == string(TriggerBranch) && !r.CreatedAt.Before(lock.AcquiredAt) && slices.Contains([]string{"queued", "running", "held", "lock_wait"}, r.State)
}
func (r IssueLeaseRun) mapsIssue(v Issue) bool {
	ref := strings.TrimPrefix(r.Ref, "refs/heads/")
	if ref == r.Ref {
		return false
	}
	repo := r.Repo == v.Repo || slices.Contains(v.Lock.Repos, r.Repo)
	explicit := slices.Contains(v.Lock.Branches, r.Repo+":"+ref) || r.Repo == v.Repo && slices.Contains(v.Lock.Branches, ref)
	if explicit || slices.Contains(v.Lock.Repos, r.Repo) {
		return true
	}
	if !repo || !strings.HasPrefix(ref, "fix/") {
		return false
	}
	for _, part := range strings.Split(strings.TrimPrefix(ref, "fix/"), "-") {
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			break
		}
		if id == v.ID {
			return true
		}
	}
	return false
}

// Release preserves the last worker without retaining a write fence.
func (v *Issue) Release(now time.Time) bool {
	if v.Lock == nil {
		return false
	}
	lock := *v.Lock
	lock.EndedAt = &now
	lock.RunLive, lock.RunID, lock.RunState, lock.SecondsLeft = false, "", "", 0
	v.LastWorker, v.Lock = &lock, nil
	return true
}

func (l IssueLock) Stale(now time.Time) bool {
	end := l.ExpiresAt
	if l.EndedAt != nil {
		end = *l.EndedAt
	}
	return !l.Live(now) && now.After(end.Add(2*time.Hour))
}

func (p IssuePatch) ReleasesLease() bool {
	return p.WorkStatus != nil && (*p.WorkStatus == IssueReview || *p.WorkStatus == IssueWaiting)
}
