package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/oberthci/oberth/internal/model"
)

// IssueNoteRewrite identifies candidate headers without reporting body text.
type IssueNoteRewrite struct {
	ID    int64 `json:"id"`
	Lines []int `json:"lines"`
}

// MigrateIssueNotes opens an existing database for offline administrator use.
// It applies no schema migrations. A dry run opens the database read-only.
func MigrateIssueNotes(ctx context.Context, path string, apply bool) ([]IssueNoteRewrite, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, databaseError(err)
	}
	if !filepath.IsAbs(path) || !info.Mode().IsRegular() {
		return nil, refuse(invalid, nil)
	}
	mode := "ro"
	if apply {
		mode = "rw"
	}
	db := pool(path, mode, Options{BusyTimeout: 5 * time.Second}, 1)
	defer func() { _ = db.Close() }()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !apply})
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	var schemaNumber int
	if err = tx.QueryRowContext(ctx, `SELECT schema_number FROM protocol WHERE singleton=1`).Scan(&schemaNumber); err != nil {
		return nil, databaseError(err)
	}
	if schemaNumber != Schema {
		return nil, refuse(schema, nil)
	}
	report, err := rewriteIssueNotes(ctx, tx, apply)
	if err != nil || !apply {
		return report, err
	}
	if err = tx.Commit(); err != nil {
		return nil, databaseError(err)
	}
	return report, nil
}

type issueNoteBody struct {
	id   int64
	body string
}

func rewriteIssueNotes(ctx context.Context, tx *sql.Tx, apply bool) ([]IssueNoteRewrite, error) {
	identities, err := issueNoteIdentities(ctx, tx)
	if err != nil {
		return nil, err
	}
	report := []IssueNoteRewrite{}
	var after int64
	for {
		batch, err := issueNoteBodies(ctx, tx, after)
		if err != nil || len(batch) == 0 {
			return report, err
		}
		for _, v := range batch {
			body, lines := stripLegacyNoteHosts(v.body, identities)
			if len(lines) == 0 {
				continue
			}
			if apply {
				if _, err := tx.ExecContext(ctx, `UPDATE issues SET revision=revision+1,value=json_set(value,'$.body',?,'$.revision',revision+1) WHERE id=?`, body, v.id); err != nil {
					return nil, databaseError(err)
				}
			}
			report = append(report, IssueNoteRewrite{ID: v.id, Lines: lines})
		}
		after = batch[len(batch)-1].id
	}
}

func issueNoteIdentities(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT identity FROM keys`)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	identities := map[string]bool{}
	for rows.Next() {
		var identity string
		if err = rows.Scan(&identity); err != nil {
			return nil, databaseError(err)
		}
		identities[identity] = true
	}
	return identities, databaseError(rows.Err())
}

func issueNoteBodies(ctx context.Context, tx *sql.Tx, after int64) ([]issueNoteBody, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,json_extract(value,'$.body') FROM issues WHERE id>? ORDER BY id LIMIT 128`, after)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	var batch []issueNoteBody
	for rows.Next() {
		var v issueNoteBody
		if err = rows.Scan(&v.id, &v.body); err != nil {
			return nil, databaseError(err)
		}
		batch = append(batch, v)
	}
	return batch, databaseError(rows.Err())
}

func stripLegacyNoteHosts(body string, identities map[string]bool) (string, []int) {
	lines := strings.Split(body, "\n")
	var changed []int
	for i := 2; i < len(lines)-1; i++ {
		value, bracket := strings.CutPrefix(lines[i], "[")
		value, closed := strings.CutSuffix(value, "]")
		if lines[i-1] != "" || !bracket || !closed || identities[value] {
			continue
		}
		// The fallback identity can itself contain an @. The host cannot.
		at := strings.LastIndexByte(value, '@')
		if at < 1 || !(model.IssueLockDisplay{Host: value[at+1:]}).Valid() {
			continue
		}
		label := value[:at]
		if !identities[label] && (strings.ContainsRune(label, '@') || !validLegacyNoteLabel(label)) {
			continue
		}
		lines[i] = "[" + label + "]"
		changed = append(changed, i+1)
	}
	return strings.Join(lines, "\n"), changed
}

func validLegacyNoteLabel(label string) bool {
	return len(label) <= 256 && strings.TrimSpace(label) == label && !strings.ContainsFunc(label, unicode.IsControl)
}
