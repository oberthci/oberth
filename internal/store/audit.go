package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type mutation struct {
	actor, action, resource, id string
	details                     any
}

// auditOnlyMutation retains evidence for a folded reason without applying a
// run change or publishing its events.
type auditOnlyMutation struct{ details any }

func (auditOnlyMutation) Error() string { return "audit-only mutation" }

func (s *Store) change(ctx context.Context, m mutation, apply func(*sql.Tx) error, events ...stateport.EventWrite) error {
	if m.actor == "" {
		return refuse(invalid, nil)
	}
	if err := validateEvents(events); err != nil {
		return err
	}
	var completed time.Time
	return s.groupWrite(ctx, func(tx *sql.Tx) error {
		if err := s.mutationChange(ctx, tx, m); err != nil {
			return err
		}
		writes := events
		if err := apply(tx); err != nil {
			var audit auditOnlyMutation
			if !errors.As(err, &audit) {
				return err
			}
			m.details, writes = audit.details, nil
		}
		var err error
		completed, err = s.prepareMutation(ctx, tx, m, writes)
		return err
	}, func() error {
		if err := s.purgeMutationStep(m, "after-commit"); err != nil {
			return commitFailure{err}
		}
		if m.action == "backup.completed" {
			s.backupMu.Lock()
			s.lastBackup = completed
			s.backupMu.Unlock()
		}
		s.publishChanges()
		return nil
	})
}

func genesis() string { return stateport.AuditGenesis() }

func (s *Store) appendAudit(ctx context.Context, tx *sql.Tx, m mutation) error {
	return s.writeAudit(ctx, tx, m, true)
}

func (s *Store) writeAudit(ctx context.Context, tx *sql.Tx, m mutation, changed bool) error {
	if m.action == restoreSeamAction {
		return refuse(invalid, nil)
	}
	if changed {
		if err := s.mutationChange(ctx, tx, m); err != nil {
			return err
		}
	}
	var head stateport.AuditHead
	if err := tx.QueryRowContext(ctx, `SELECT id,hash FROM audit_head WHERE singleton=1`).Scan(&head.ID, &head.SHA256); err != nil {
		return databaseError(err)
	}
	details, err := json.Marshal(m.details)
	if err != nil {
		return refuse(invalid, err)
	}
	if lease := stateport.AgentLeaseAttribution(ctx, m.actor); lease.ID != "" {
		details, err = leaseAuditDetails(details, lease)
		if err != nil {
			return refuse(invalid, err)
		}
	}
	action := model.AuditAction{
		ID:           head.ID + 1,
		Actor:        m.actor,
		Action:       m.action,
		ResourceType: m.resource,
		ResourceID:   m.id,
		Details:      string(details),
		CreatedAt:    s.options.Clock().UTC(),
	}
	hash := stateport.AuditDigest(s.options.Protocol.AuditDomain, head.SHA256, action)
	stored, err := storePayloadJSON(ctx, tx, details, "audit")
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit VALUES(?,?,?,?,?,?,?,?,?)`, action.ID, action.Actor, action.Action,
		action.ResourceType, action.ResourceID, string(stored), action.CreatedAt.Format(timestampFormat), head.SHA256, hash)
	if err != nil {
		return databaseError(err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE audit_head SET id=?,hash=? WHERE singleton=1`, action.ID, hash); err != nil {
		return databaseError(err)
	}
	s.noteAudit(head.ID, action.ID)
	return nil
}

func leaseAuditDetails(details json.RawMessage, lease model.AgentLeaseAttribution) ([]byte, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(details, &fields) != nil {
		fields = map[string]json.RawMessage{"value": details}
	} else if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	fields["lease"], _ = json.Marshal(lease)
	return json.Marshal(fields)
}

// Audit verifies the returned page and its link to the preceding row.
func (s *Store) Audit(ctx context.Context, after int64, limit int) ([]model.AuditAction, stateport.AuditHead, error) {
	if after < 0 || limit < 1 || limit > 200 {
		return nil, stateport.AuditHead{}, refuse(invalid, nil)
	}
	tx, err := s.auditReaders.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, stateport.AuditHead{}, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	head, err := auditHead(ctx, tx)
	if err != nil {
		return nil, head, err
	}
	actions, last, err := s.auditPage(ctx, tx, after, limit)
	if err != nil {
		return nil, head, err
	}
	if (len(actions) < limit || last.ID >= head.ID) && last != head {
		return nil, head, refuse(corrupt, nil)
	}
	return actions, head, nil
}

func auditHead(ctx context.Context, tx *sql.Tx) (stateport.AuditHead, error) {
	var stored stateport.AuditHead
	if err := tx.QueryRowContext(ctx, `SELECT id,hash FROM audit_head WHERE singleton=1`).Scan(&stored.ID, &stored.SHA256); err != nil {
		return stored, requiredRow(err)
	}
	tail := stateport.AuditHead{SHA256: genesis()}
	err := tx.QueryRowContext(ctx, `SELECT id,hash FROM audit ORDER BY id DESC LIMIT 1`).Scan(&tail.ID, &tail.SHA256)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return stored, databaseError(err)
	}
	if stored != tail {
		return stored, refuse(corrupt, nil)
	}
	return stored, nil
}

func (s *Store) auditPage(ctx context.Context, tx *sql.Tx, after int64, limit int) ([]model.AuditAction, stateport.AuditHead, error) {
	previous := stateport.AuditHead{SHA256: genesis()}
	err := tx.QueryRowContext(ctx, `SELECT id,hash FROM audit WHERE id<=? ORDER BY id DESC LIMIT 1`, after).Scan(&previous.ID, &previous.SHA256)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, previous, databaseError(err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,actor,action,resource_type,resource_id,details,created_at,previous,hash FROM audit WHERE id>? ORDER
BY id LIMIT ?`, after, limit)
	if err != nil {
		return nil, previous, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	actions := make([]model.AuditAction, 0)
	for rows.Next() {
		action, link, hash, err := scanAudit(ctx, tx, rows)
		if err != nil {
			return nil, previous, err
		}
		if err := auditLinkError(s.options.Protocol.AuditDomain, previous, stateport.AuditRecord{AuditAction: action, PreviousSHA256: link, SHA256: hash}); err != nil {
			return nil, previous, err
		}
		previous = stateport.AuditHead{ID: action.ID, SHA256: hash}
		actions = append(actions, action)
	}
	return actions, previous, databaseError(rows.Err())
}

func scanAudit(ctx context.Context, tx *sql.Tx, rows *sql.Rows) (model.AuditAction, string, string, error) {
	return scanAuditWith(ctx, tx, rows, resolvePayloadJSON)
}

type payloadResolver func(context.Context, *sql.Tx, []byte, string) ([]byte, error)

func scanAuditWith(ctx context.Context, tx *sql.Tx, rows *sql.Rows, resolve payloadResolver) (model.AuditAction, string, string, error) {
	var action model.AuditAction
	var timestamp, previous, hash string
	err := rows.Scan(&action.ID, &action.Actor, &action.Action, &action.ResourceType, &action.ResourceID, &action.Details, &timestamp, &previous, &hash)
	if err != nil {
		return action, previous, hash, databaseError(err)
	}
	details, err := resolve(ctx, tx, []byte(action.Details), "audit")
	if err != nil {
		return action, previous, hash, err
	}
	action.Details = string(details)
	// Every release writes audit times in timestampFormat, and the chain
	// digest binds them: a time that does not parse is an edit, not an
	// older format.
	action.CreatedAt, err = time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return action, previous, hash, refuse(corrupt, err)
	}
	return action, previous, hash, nil
}

func verifyAudit(ctx context.Context, tx *sql.Tx, domain string) (stateport.AuditHead, error) {
	return verifyAuditWith(ctx, tx, domain, resolvePayloadJSON)
}

func verifyAuditWith(ctx context.Context, tx *sql.Tx, domain string, resolve payloadResolver) (stateport.AuditHead, error) {
	head := stateport.AuditHead{SHA256: genesis()}
	rows, err := tx.QueryContext(ctx, `SELECT id,actor,action,resource_type,resource_id,details,created_at,previous,hash FROM audit ORDER BY id`)
	if err != nil {
		return head, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		action, previous, hash, err := scanAuditWith(ctx, tx, rows, resolve)
		if err != nil {
			return head, databaseError(err)
		}
		if err := auditLinkError(domain, head, stateport.AuditRecord{AuditAction: action, PreviousSHA256: previous, SHA256: hash}); err != nil {
			return head, err
		}
		head = stateport.AuditHead{ID: action.ID, SHA256: hash}
	}
	if err := rows.Err(); err != nil {
		return head, databaseError(err)
	}
	var stored stateport.AuditHead
	if err := tx.QueryRowContext(ctx, `SELECT id,hash FROM audit_head WHERE singleton=1`).Scan(&stored.ID, &stored.SHA256); err != nil {
		return head, requiredRow(err)
	}
	if head != stored {
		return head, refuse(corrupt, nil)
	}
	return head, nil
}

type unchanged struct{}

func (unchanged) Error() string { return "unchanged" }

// commitFailure distinguishes an unconfirmed commit from a known rollback.
type commitFailure struct{ error }

func (e commitFailure) Unwrap() error { return e.error }

func mutationBackupAtHead(ctx context.Context, tx *sql.Tx, action string) (time.Time, error) {
	if action != "backup.completed" {
		return time.Time{}, nil
	}
	return backupAtHead(ctx, tx)
}

func (s *Store) purgeMutationStep(m mutation, point string) error {
	if m.action == "logs.purge.begin" || m.action == "logs.purge.finish" {
		return s.purgeStep(m.action + "." + point)
	}
	return nil
}

func (s *Store) prepareMutation(ctx context.Context, tx *sql.Tx, m mutation, events []stateport.EventWrite) (time.Time, error) {
	if err := s.purgeMutationStep(m, "before-audit"); err != nil {
		return time.Time{}, err
	}
	if err := s.appendAudit(ctx, tx, m); err != nil {
		return time.Time{}, err
	}
	if err := s.closeReleasedIssues(ctx, tx, m); err != nil {
		return time.Time{}, err
	}
	if err := s.purgeMutationStep(m, "after-audit"); err != nil {
		return time.Time{}, err
	}
	completed, err := mutationBackupAtHead(ctx, tx, m.action)
	if err != nil {
		return time.Time{}, err
	}
	if err := s.writeEvents(ctx, tx, events); err != nil {
		return time.Time{}, err
	}
	if err := s.purgeMutationStep(m, "before-commit"); err != nil {
		return time.Time{}, err
	}
	return completed, nil
}
