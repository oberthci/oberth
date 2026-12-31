package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// Claims share the receive transaction and its replay fence. Only the issue IDs
// named by a fix branch can be written; labels never widen repository authority.
func (s *Store) claimReceivedIssues(ctx context.Context, tx *sql.Tx, b preparedBatch) ([]string, error) {
	var lines []string
	claimed := map[int64]bool{}
	positions := map[int64]int{}
	for _, r := range b.Received {
		if r.ObjectSHA == "" {
			continue
		}
		ids, claimable := model.FixBranchIssues(r.Ref)
		if !claimable {
			continue
		}
		for _, id := range ids {
			if claimed[id] {
				continue
			}
			reason, err := s.claimPushedIssue(ctx, tx, b, stateport.IssueBranch{Ref: r.Ref, IssueID: id})
			if err != nil {
				return nil, err
			}
			line := publicerr.IssueClaimLine(id, reason)
			if at, ok := positions[id]; ok {
				lines[at] = line
			} else {
				positions[id] = len(lines)
				lines = append(lines, line)
			}
			claimed[id] = reason == "claimed for 60m"
		}
	}
	return lines, nil
}

func pushIssueCandidate(ctx context.Context, tx *sql.Tx, b preparedBatch, id int64) (model.Issue, string, error) {
	if !b.Actor.CanTouchRepository(b.Repository) {
		return model.Issue{}, "no access", nil
	}
	// Scope the metadata lookup before reporting the repository or decoding the issue.
	scope := stateport.IssueScope{}
	if len(b.Actor.Scope) > 0 {
		scope.Upstreams = b.Actor.Scope
	}
	predicate, args := scopedIssuePredicate(scope)
	var repo, upstream string
	err := tx.QueryRowContext(ctx, `SELECT repo,upstream FROM issues WHERE id=? AND `+predicate, append([]any{id}, args...)...).Scan(&repo, &upstream)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Issue{}, "no access", nil
	}
	if err != nil {
		return model.Issue{}, "", databaseError(err)
	}
	if upstream != upstreamOf(b.Repository) || repo != "" && repo != b.Repository {
		return model.Issue{}, "other repository", nil
	}
	v, err := readIssue(ctx, tx, id)
	if err == nil && repo == "" && v.Kind != model.IssueManual {
		return model.Issue{}, "no access", nil
	}
	return v, "", err
}

func (s *Store) pushedIssue(ctx context.Context, tx *sql.Tx, b preparedBatch, at stateport.IssueBranch) (model.Issue, string, error) {
	v, reason, err := pushIssueCandidate(ctx, tx, b, at.IssueID)
	if err != nil || reason != "" {
		return v, reason, err
	}
	reason = pushIssueRefusal(v)
	if reason != "" {
		return v, reason, nil
	}
	if v.Branch == "" {
		return v, "", nil
	}
	if v.Branch != at.Ref {
		if v.VerificationLinkPinned() {
			return v, "branch differs", nil
		}
		ended, err := s.pushedLinkEnded(ctx, tx, b, v)
		if err != nil {
			return v, "", err
		}
		if !ended {
			return v, "branch differs", nil
		}
		v.Branch, v.Lock = "", nil
		return v, "", nil
	}
	merged, err := s.mergedLeaseIssues(ctx, tx, []int64{at.IssueID})
	if err != nil {
		return v, "", err
	}
	if _, ok := merged[at.IssueID]; ok {
		return v, "branch merged", nil
	}
	return v, "", nil
}

func (s *Store) pushedLinkEnded(ctx context.Context, tx *sql.Tx, b preparedBatch, v model.Issue) (bool, error) {
	var head string
	var ended bool
	err := tx.QueryRowContext(ctx, `SELECT h.object_sha,h.deleted FROM receive_heads h JOIN repositories r ON r.id=h.repo_id WHERE r.canonical=? AND h.ref=?`, v.Repo, v.Branch).Scan(&head, &ended)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, databaseError(err)
	}
	for _, r := range b.Received {
		if r.Ref == v.Branch {
			head, ended = r.ObjectSHA, r.ObjectSHA == ""
		}
	}
	if ended || head == "" {
		return ended, nil
	}
	evidence := evidenceState{}
	if err := evidence.load(ctx, tx, nil, []string{v.Repo}); err != nil {
		return false, err
	}
	promotions, receipts := evidence.records()
	promotions = slices.DeleteFunc(promotions, func(p model.Promotion) bool {
		return p.Repo != v.Repo || p.SourceRef != v.Branch || p.SourceSHA != head
	})
	return len(model.IssueDeliveryHistory(promotions, receipts)[v.Repo][v.Branch]) != 0, nil
}

func pushIssueRefusal(v model.Issue) string {
	if v.AwaitingVerification != nil {
		return "awaiting verification"
	}
	if v.State != model.IssueOpen {
		return "closed"
	}
	return ""
}

func (s *Store) claimPushedIssue(ctx context.Context, tx *sql.Tx, b preparedBatch, at stateport.IssueBranch) (string, error) {
	v, reason, err := s.pushedIssue(ctx, tx, b, at)
	if err != nil || reason != "" {
		return reason, err
	}
	id, branch := at.IssueID, at.Ref
	now := s.options.Clock().UTC()
	work, err := s.issueWork(ctx, tx, issueLeaseScope(id), now)
	if err != nil {
		return "", err
	}
	q := stateport.IssueLockRequest{Owner: b.Actor.Identity, Agent: b.ClaimAgent, Display: model.IssueLockDisplay{Host: b.ClaimHost}}
	observed := work[id]
	if observed.CheckHolder(q.Session(), now) != nil {
		return "locked by another agent", nil
	}
	before, renewed := takePushedClaim(&v, observed, q, now)
	linking := v.Branch == ""
	if linking {
		v.Repo, v.Branch = b.Repository, branch
		v.Revision++
		v.UpdatedAt = now
		reason, err = s.savePushedIssueLink(ctx, tx, &v)
	} else {
		err = s.saveIssueLease(ctx, tx, v)
	}
	if reason != "" || err != nil {
		return reason, err
	}
	if err := s.appendAudit(ctx, tx, mutation{b.Actor.Identity, "issue.lock", "issue", formatID(id), map[string]any{"receive_id": b.ReceiveID, "request": q}}); err != nil {
		return "", err
	}
	if linking || !renewed {
		event := pushedIssueEvent{receive: b.ReceiveID, actor: b.Actor.Identity, kind: model.EventIssueLeased, at: now}
		if err := s.writeEvents(ctx, tx, event.writes(before, v)); err != nil {
			return "", err
		}
	}
	return "claimed for 60m", nil
}

// takePushedClaim gives v to the pusher and returns the issue as readers saw
// it before; renewed means the pusher already held a live claim.
func takePushedClaim(v *model.Issue, observed model.IssueLock, q stateport.IssueLockRequest, now time.Time) (model.Issue, bool) {
	before := *v
	renewed := v.Lock != nil && observed.Live(now) && v.Lock.HeldBy(q.Session())
	if renewed {
		v.Lock = v.Lock.Clone()
		v.Lock.ExpiresAt = now.Add(model.IssueLeaseDuration)
	} else {
		before.Lock = nil
		v.Lock = q.Lock(nil, now)
		v.Lock.FromPush = true
	}
	v.LastWorker = nil
	return before, renewed
}

type pushedIssueEvent struct {
	receive, actor string
	kind           model.EventKind
	at             time.Time
}

func (e pushedIssueEvent) writes(before, after model.Issue) []stateport.EventWrite {
	kind := string(e.kind)
	action := stateport.Action{Actor: e.actor, Events: []stateport.EventWrite{{
		Dedupe: kind + ":receive:" + e.receive + ":" + formatID(after.ID),
		Event:  model.AgentEvent{Kind: kind, At: e.at, Ref: after.Branch, Summary: strings.ReplaceAll(kind, ".", " ")},
	}}}
	action.ObserveIssueChange(before, after)
	return action.Events
}

func (s *Store) savePushedIssueLink(ctx context.Context, tx *sql.Tx, v *model.Issue) (string, error) {
	if err := model.CheckIssueBudget(*v); err != nil {
		if publicerr.Classify(err).Code() == publicerr.InvalidInput {
			return "issue full; not claimed", nil
		}
		return "", err
	}
	return "", s.saveAuthoredIssue(ctx, tx, v, false)
}

// ReceiveClaims reads the immutable claim receipt, including on delivery replay.
func (s *Store) ReceiveClaims(ctx context.Context, id string) ([]string, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	var body []byte
	if err := tx.QueryRowContext(ctx, `SELECT binding FROM receives WHERE id=?`, id).Scan(&body); err != nil {
		return nil, databaseError(err)
	}
	body, err = resolvePayloadJSON(ctx, tx, body, "receive")
	if err != nil {
		return nil, err
	}
	var binding receiveBinding
	if err := json.Unmarshal(body, &binding); err != nil {
		return nil, undecodable(receiveRecord, err)
	}
	return binding.ClaimLines, nil
}

// Claims lead, as in leaseHistoryFrom.
const branchClaimsQuery = `SELECT i.id FROM issue_leases l CROSS JOIN issues i ON i.id=l.issue_id WHERE l.released=0 AND i.repo=? AND json_extract(i.value,'$.branch')=?`

func branchClaimIDs(ctx context.Context, tx *sql.Tx, r model.CIRequest) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, branchClaimsQuery, r.Repo, r.Ref)
	if err != nil {
		return nil, databaseError(err)
	}
	var ids []int64
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return databaseError(err)
		}
		ids = append(ids, id)
		return nil
	})
	return ids, err
}

func (s *Store) releaseBranchClaims(ctx context.Context, tx *sql.Tx, r model.CIRequest) error {
	ids, err := branchClaimIDs(ctx, tx, r)
	if err != nil || len(ids) == 0 {
		return err
	}
	now := s.options.Clock().UTC()
	scope := issueScope{sql: "issues.id IN (SELECT value FROM json_each(?))",
		args: []any{encode(ids)}, in: func(v *issueFact) bool { return v.repo == r.Repo }}
	work, err := s.issueWork(ctx, tx, scope, now)
	if err != nil {
		return err
	}
	for _, id := range ids {
		v, err := readIssue(ctx, tx, id)
		if err != nil {
			return err
		}
		before := v
		lock, observed := work[id]
		ended, live := deletedClaimEnd(lock, observed, now)
		if !v.Release(ended) {
			continue
		}
		if err := s.saveIssueLease(ctx, tx, v); err != nil {
			return err
		}
		if live {
			event := pushedIssueEvent{receive: r.ReceiveID, actor: r.Actor.Identity, kind: model.EventIssueReleased, at: now}
			if err := s.writeEvents(ctx, tx, event.writes(before, v)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Retiring a stored claim must not move an end readers already observed.
func deletedClaimEnd(lock model.IssueLock, observed bool, now time.Time) (time.Time, bool) {
	if !observed {
		return now, false
	}
	if lock.Live(now) {
		return now, true
	}
	return lock.WorkEndedAt(), false
}
