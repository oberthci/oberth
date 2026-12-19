package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

const restoreSeamAction = "backup.restore"

type auditEnd struct {
	Head stateport.AuditHead `json:"head"`
	Time string              `json:"time"`
}

type auditSeam struct {
	End auditEnd `json:"old_chain"`
}

// auditEndError checks the shape of a chain endpoint: an endpoint this
// release cannot read is an undecodable audit record.
func auditEndError(end auditEnd) error {
	if end.Head.ID == 0 {
		if end.Head.SHA256 != genesis() || end.Time != "" {
			return undecodable(auditRecord, nil)
		}
		return nil
	}
	if end.Head.ID < 0 || !validAuditDigest(end.Head.SHA256) {
		return undecodable(auditRecord, nil)
	}
	if _, err := time.Parse(time.RFC3339Nano, end.Time); err != nil {
		return undecodable(auditRecord, err)
	}
	return nil
}

func validAuditDigest(digest string) bool {
	bytes, err := hex.DecodeString(digest)
	return err == nil && len(bytes) == 32
}

// A seam is permitted only as the first entry. Its old head is the preceding
// hash; all following entries must be consecutive ordinary chain links.
// The digest and the chain position are checked first: a seam that keeps
// them but cannot be decoded is an undecodable audit record, not a broken chain.
func auditLinkError(domain string, head stateport.AuditHead, record stateport.AuditRecord) error {
	action, previous, hash := record.AuditAction, record.PreviousSHA256, record.SHA256
	if action.ID != head.ID+1 || hash != stateport.AuditDigest(domain, previous, action) {
		return refuse(corrupt, nil)
	}
	if action.Action != restoreSeamAction {
		if previous != head.SHA256 {
			return refuse(corrupt, nil)
		}
		return nil
	}
	if head.ID != 0 || head.SHA256 != genesis() || action.Actor != "restore" || action.ResourceType != "installation" {
		return refuse(corrupt, nil)
	}
	var seam auditSeam
	if err := json.Unmarshal([]byte(action.Details), &seam); err != nil {
		return undecodable(auditRecord, err)
	}
	if err := auditEndError(seam.End); err != nil {
		return err
	}
	if previous != seam.End.Head.SHA256 {
		return refuse(corrupt, nil)
	}
	return nil
}

// The essential snapshot carries its own chain boundary. Restore copies it
// unchanged; the member digest binds the seam together with the retained rows.
func snapshotAuditSeam(ctx context.Context, tx *sql.Tx, protocol stateport.Protocol, end auditEnd) error {
	head, err := auditHead(ctx, tx)
	if err != nil {
		return err
	}
	if head.ID != 0 || head.SHA256 != genesis() {
		return refuse(corrupt, nil)
	}
	details, err := json.Marshal(auditSeam{End: end})
	if err != nil {
		return err
	}
	// Date the boundary at the omitted chain's endpoint, using no live clock.
	var at time.Time
	if end.Time != "" {
		at, err = time.Parse(time.RFC3339Nano, end.Time)
		if err != nil {
			return undecodable(auditRecord, err)
		}
	}
	action := model.AuditAction{ID: 1, Actor: "restore", Action: restoreSeamAction, ResourceType: "installation", Details: string(details), CreatedAt: at}
	hash := stateport.AuditDigest(protocol.AuditDomain, end.Head.SHA256, action)
	if err := auditLinkError(protocol.AuditDomain, head, stateport.AuditRecord{AuditAction: action, PreviousSHA256: end.Head.SHA256, SHA256: hash}); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit VALUES(?,?,?,?,?,?,?,?,?)`, action.ID, action.Actor, action.Action, action.ResourceType, action.ResourceID, action.Details, action.CreatedAt.Format(timestampFormat), end.Head.SHA256, hash); err != nil {
		return databaseError(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE audit_head SET id=?,hash=? WHERE singleton=1`, action.ID, hash); err != nil {
		return databaseError(err)
	}
	return nil
}
