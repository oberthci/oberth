package model

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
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
	s.Agent = s.AgentLabel()
	return s
}
func (s IssueSession) Key() string { return s.Owner + "\x00" + s.Agent + "\x00" + s.Host }

// AgentLabel is the display label, defaulting to the authenticated owner.
func (s IssueSession) AgentLabel() string {
	if s.Agent == "" {
		return s.Owner
	}
	return s.Agent
}

// AgentKey groups live claims in the roster. Lease sessions also include the host.
func (s IssueSession) AgentKey() string { return s.Owner + "\x00" + s.AgentLabel() }

func (l IssueLock) Session() IssueSession {
	return IssueSession{Owner: l.Owner, Agent: l.Agent, Host: l.Host}
}

// RenewedAt derives the last base-lease renewal from its fixed duration.
func (l IssueLock) RenewedAt() time.Time { return l.ExpiresAt.Add(-IssueLeaseDuration) }

func (l IssueLock) HeldBy(s IssueSession) bool { return l.Session() == s }
func (l IssueLock) Live(now time.Time) bool {
	return l.EndedAt == nil && (now.Before(l.ExpiresAt) || l.RunLive)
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
	Sequence                                   int64
}

func (r IssueLeaseRun) NewerThan(other *IssueLeaseRun) bool {
	return other == nil || r.Sequence > other.Sequence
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
	ids, _ := FixBranchIssues(r.Ref)
	return slices.Contains(ids, v.ID)
}

// Release preserves the last worker without retaining a write fence.
func (v *Issue) Release(now time.Time) bool {
	if v.Lock == nil {
		return false
	}
	lock := *v.Lock
	lock.EndedAt = &now
	lock.AgentRun = nil
	lock.RunLive, lock.RunID, lock.RunState, lock.SecondsLeft = false, "", "", 0
	v.LastWorker, v.Lock = &lock, nil
	return true
}

// ObserveMerge ends the claim at its first qualifying landing in a read projection.
// A claim that ended or ran out before the landing keeps that earlier end.
func (l *IssueLock) ObserveMerge(end time.Time) {
	if worked := l.WorkEndedAt(); end.IsZero() && l.EndedAt != nil || end.After(worked) {
		end = worked
	}
	if end.Before(l.AcquiredAt) {
		end = l.AcquiredAt
	}
	l.EndedAt, l.Merged = &end, true
	l.AgentRun = nil
	l.RunLive, l.RunID, l.RunState, l.SecondsLeft = false, "", "", 0
}

// WorkEndedAt is the observed end of an inactive lease or its natural expiry.
func (l IssueLock) WorkEndedAt() time.Time {
	if l.EndedAt != nil {
		return *l.EndedAt
	}
	return l.ExpiresAt
}

// FixBranchIssues shares leading-ID parsing with run evidence. Claimable also
// requires canonical positive IDs and a slug; existing run mappings keep their scope.
func FixBranchIssues(ref string) (ids []int64, claimable bool) {
	branch, ok := strings.CutPrefix(ref, "refs/heads/fix/")
	if !ok {
		return nil, false
	}
	canonical := true
	for i, part := range strings.Split(branch, "-") {
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return ids, canonical && part != "" && i > 0
		}
		canonical = canonical && id > 0 && strconv.FormatInt(id, 10) == part
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, false
}

// ClaimNext is pull-only advice for the owner; a live run prevents expiry.
func ClaimNext(v Issue, owner string, now time.Time) *stepmodel.NextStep {
	message := claimNotice(v, owner, now)
	if message == "" {
		return nil
	}
	next := stepmodel.NextCall("issue_get", map[string]any{"id": v.ID})
	next.Message = message
	return next
}

func claimNotice(v Issue, owner string, now time.Time) string {
	lock := v.Lock
	if lock == nil {
		lock = v.LastWorker
	}
	if lock == nil || lock.Owner != owner || lock.Migrated {
		return ""
	}
	if !lock.Live(now) {
		return fmt.Sprintf("claim #%d ended", v.ID)
	}
	if lock.RunLive || lock.ExpiresAt.Sub(now) > 15*time.Minute {
		return ""
	}
	minutes := (lock.Remaining(now) + 59) / 60
	line := fmt.Sprintf("claim #%d ends in %dm; push to keep", v.ID, minutes)
	if len(line) > 40 {
		return fmt.Sprintf("#%d push to keep", v.ID)
	}
	return line
}
