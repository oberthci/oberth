package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/oberthci/oberth/internal/stateport"
)

// Receive heads are updated with the immutable receipt in one transaction.
// Readers share the keyed projection; only migration replays receive history.
func rebuildReceivedIndex(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM receive_heads`); err != nil {
		return databaseError(err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT repo_id,binding FROM receives ORDER BY rowid`)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var repoID int64
		var body []byte
		if err := rows.Scan(&repoID, &body); err != nil {
			return databaseError(err)
		}
		if err := indexReceiveReceipt(ctx, tx, repoID, body); err != nil {
			return err
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return databaseError(err)
	}

	return nil
}

func indexReceiveReceipt(ctx context.Context, tx *sql.Tx, repoID int64, body []byte) error {
	var binding receiveBinding
	if err := json.Unmarshal(body, &binding); err != nil {
		return refuse(corrupt, err)
	}
	for _, r := range binding.Received {
		entry := receivedIndexEntry{repoID: repoID, ref: r.Ref, object: r.ObjectSHA, heads: receiptHeads(binding, r)}
		if err := indexReceivedHeads(ctx, tx, entry); err != nil {
			return err
		}
	}
	for _, deletion := range binding.Deletions {
		if err := indexReceivedDeletion(ctx, tx, repoID, deletion.Request.Ref); err != nil {
			return err
		}
	}
	return nil
}

type receivedIndexEntry struct {
	repoID      int64
	ref, object string
	heads       []string
}

func indexReceivedHeads(ctx context.Context, tx *sql.Tx, entry receivedIndexEntry) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO receive_heads(repo_id,ref,object_sha,heads,deleted) VALUES(?,?,?,?,?)
ON CONFLICT(repo_id,ref) DO UPDATE SET object_sha=excluded.object_sha,heads=excluded.heads,deleted=excluded.deleted`, entry.repoID, entry.ref, entry.object, encode(entry.heads), entry.object == "")
	return databaseError(err)
}

func captureReceivedHeads(ctx context.Context, tx *sql.Tx, repoID int64, batch preparedBatch) ([]byte, error) {
	binding := batch.binding
	binding.Heads = make(map[string][]string, len(batch.Received))
	for _, r := range batch.Received {
		var object string
		var body []byte
		err := tx.QueryRowContext(ctx, `SELECT object_sha,heads FROM receive_heads WHERE repo_id=? AND ref=?`, repoID, r.Ref).Scan(&object, &body)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, databaseError(err)
		}
		var previous []string
		if body != nil {
			if err := json.Unmarshal(body, &previous); err != nil {
				return nil, refuse(corrupt, err)
			}
		}
		heads := stateport.InheritReceivedHeads(r.PreviousSHA, object, previous)
		binding.Heads[r.Ref] = heads
		if err := indexReceivedHeads(ctx, tx, receivedIndexEntry{repoID: repoID, ref: r.Ref, object: r.ObjectSHA, heads: heads}); err != nil {
			return nil, err
		}
	}
	for _, deletion := range batch.Deletions {
		if err := indexReceivedDeletion(ctx, tx, repoID, deletion.Request.Ref); err != nil {
			return nil, err
		}
	}
	if len(batch.Received) == 0 && len(binding.ClaimLines) == 0 {
		return batch.body, nil
	}
	return json.Marshal(binding)
}

func (s *Store) lastReceivedHeads(ctx context.Context, q stateport.ReceivedRef) ([]string, error) {
	var body []byte
	err := s.readers.QueryRowContext(ctx, `SELECT h.heads FROM receive_heads h
 JOIN repositories r ON r.id=h.repo_id WHERE r.canonical=? AND h.ref=? AND h.object_sha=?`, q.Repo, q.Ref, q.ObjectSHA).Scan(&body)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, databaseError(err)
	}
	var heads []string
	if body != nil {
		if err := json.Unmarshal(body, &heads); err != nil {
			return nil, refuse(corrupt, err)
		}
	}
	return heads, nil
}

func indexReceivedDeletion(ctx context.Context, tx *sql.Tx, repoID int64, ref string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO receive_heads(repo_id,ref,object_sha,heads,deleted) VALUES(?,?,'','null',1)
 ON CONFLICT(repo_id,ref) DO UPDATE SET deleted=1`, repoID, ref)
	return databaseError(err)
}
