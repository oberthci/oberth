package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

const restoreSeamAction = "backup.restore"

type auditSeam struct {
	End           stateport.AuditEnd `json:"old_chain"`
	ArchiveSHA256 string             `json:"archive_sha256"`
}

func validAuditEnd(end stateport.AuditEnd) bool {
	if end.Head.ID == 0 {
		return end.Head.SHA256 == genesis() && end.Time == ""
	}
	_, err := time.Parse(time.RFC3339Nano, end.Time)
	return end.Head.ID > 0 && validArchiveDigest(end.Head.SHA256) && err == nil
}

func validArchiveDigest(digest string) bool {
	bytes, err := hex.DecodeString(digest)
	return err == nil && len(bytes) == 32
}

// A seam is permitted only as the first entry. Its old head is the preceding
// hash; all following entries must be consecutive ordinary chain links.
func validAuditLink(domain string, head stateport.AuditHead, record stateport.AuditRecord) bool {
	action, previous, hash := record.AuditAction, record.PreviousSHA256, record.SHA256
	if action.ID != head.ID+1 {
		return false
	}
	if action.Action == restoreSeamAction {
		var seam auditSeam
		if head.ID != 0 || head.SHA256 != genesis() || action.Actor != "restore" || action.ResourceType != "installation" ||
			json.Unmarshal([]byte(action.Details), &seam) != nil || !validAuditEnd(seam.End) || !validArchiveDigest(seam.ArchiveSHA256) || previous != seam.End.Head.SHA256 {
			return false
		}
	} else if previous != head.SHA256 {
		return false
	}
	return hash == stateport.AuditDigest(domain, previous, action)
}

// The digest identifies the complete canonical database.tar stream. It lives in
// the restored database only, avoiding a self-referential archive digest.
func restoreAuditSeam(ctx context.Context, path string, protocol stateport.Protocol, seam auditSeam) (resultErr error) {
	db := pool(path, "rw", Options{}, 1)
	defer func() { resultErr = errors.Join(resultErr, db.Close()) }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	end := seam.End
	head, err := auditHead(ctx, tx)
	if err != nil {
		return err
	}
	if head.ID != 0 || head.SHA256 != genesis() {
		return refuse(corrupt, nil)
	}
	details, err := json.Marshal(seam)
	if err != nil {
		return err
	}
	// The offline restore has no live store clock; date its one durable receipt.
	action := model.AuditAction{ID: 1, Actor: "restore", Action: restoreSeamAction, ResourceType: "installation", Details: string(details), CreatedAt: time.Now().UTC()} //nolint:forbidigo // Offline restore records wall-clock time.
	hash := stateport.AuditDigest(protocol.AuditDomain, end.Head.SHA256, action)
	if !validAuditLink(protocol.AuditDomain, head, stateport.AuditRecord{AuditAction: action, PreviousSHA256: end.Head.SHA256, SHA256: hash}) {
		return refuse(corrupt, nil)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit VALUES(?,?,?,?,?,?,?,?,?)`, action.ID, action.Actor, action.Action, action.ResourceType, action.ResourceID, action.Details, action.CreatedAt.Format(timestampFormat), end.Head.SHA256, hash); err != nil {
		return databaseError(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE audit_head SET id=?,hash=? WHERE singleton=1`, action.ID, hash); err != nil {
		return databaseError(err)
	}
	return databaseError(tx.Commit())
}
