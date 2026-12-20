package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Only candidates with unresolved words need a diagnostic read. The page
// transaction pins these reads to the same generation as the compact facts.
func readRunListText(ctx context.Context, tx *sql.Tx, f stateport.RunListFilter, candidates []stateport.RunListCandidate) (map[int64]bool, error) {
	if f.Words == "" || f.ProjectText == nil {
		return nil, nil
	}
	pending := map[int64]int{}
	sequences := []int64{}
	for i, row := range candidates {
		if f.NeedsText(row) {
			pending[row.Sequence] = i
			sequences = append(sequences, row.Sequence)
		}
	}
	if len(sequences) == 0 {
		return nil, nil
	}
	const query = `SELECT r.sequence,r.summary FROM json_each(?) p CROSS JOIN runs r ON r.sequence=p.value`
	rows, err := tx.QueryContext(ctx, query, encode(sequences))
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	matches := map[int64]bool{}
	for rows.Next() {
		var seq int64
		var raw sql.RawBytes
		if err := rows.Scan(&seq, &raw); err != nil {
			return nil, databaseError(err)
		}
		var diagnostic struct {
			DisplayReason string                      `json:"display_reason"`
			Detail        string                      `json:"detail"`
			Diagnostic    *stepmodel.NativeDiagnostic `json:"native_diagnostic"`
		}
		if err := json.Unmarshal(raw, &diagnostic); err != nil {
			return nil, undecodable(runRecord, err)
		}
		v := stepmodel.RunSummary{DisplayReason: diagnostic.DisplayReason, Detail: diagnostic.Detail, Diagnostic: diagnostic.Diagnostic}
		if f.MatchesProjectedText(candidates[pending[seq]], v) {
			matches[seq] = true
		}
	}
	return matches, databaseError(rows.Err())
}
