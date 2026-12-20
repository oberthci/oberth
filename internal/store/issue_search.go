package store

import (
	"bytes"
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/model"
)

type issueSearch struct {
	words   []string
	matches map[int64]bool
	filter  model.IssueFilter
	scope   issueScope
}

func newIssueSearch(f model.IssueFilter, scope issueScope) *issueSearch {
	words := strings.Fields(strings.ToLower(f.Query))
	if len(words) == 0 {
		return nil
	}
	return &issueSearch{words: words, matches: map[int64]bool{}, filter: f, scope: scope}
}

func (s *issueSearch) includes(f *issueFact) bool {
	return !f.malformed && s.scope.in(f) && s.filter.IncludesKind(model.IssueKind(f.kind)) &&
		(s.filter.Repo == "" || s.filter.Repo == f.repo)
}

func (s *issueSearch) readMatches(ctx context.Context, tx *sql.Tx, facts []issueFact) error {
	pending := map[int64][]string{}
	ids := make([]int64, 0)
	for i := range facts {
		f := &facts[i]
		if !s.includes(f) {
			continue
		}
		if missing := issueSearchWords(f, s.words); len(missing) > 0 {
			pending[f.id] = missing
			ids = append(ids, f.id)
		} else {
			s.matches[f.id] = true
		}
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	const query = `SELECT i.id, json_extract(i.value,'$.body')
 FROM json_each(?) p CROSS JOIN issues i ON i.id=p.value`
	rows, err := tx.QueryContext(ctx, query, encode(ids))
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	var folded []byte
	for rows.Next() {
		var id int64
		var body sql.RawBytes
		if err := rows.Scan(&id, &body); err != nil {
			return databaseError(err)
		}
		words := pending[id]
		if !containsIssueWords(body, words) {
			folded = foldIssueBody(folded[:0], body)
			if !containsIssueWords(folded, words) {
				continue
			}
		}
		s.matches[id] = true
	}
	return databaseError(rows.Err())
}

func issueSearchWords(f *issueFact, words []string) []string {
	fields := []string{"#" + strconv.FormatInt(f.id, 10), strings.ToLower(f.title), strings.ToLower(f.shortTitle), strings.ToLower(f.repo), strings.ToLower(strings.Join(f.labels, " "))}
	var missing []string
	for _, word := range words {
		if !slices.ContainsFunc(fields, func(field string) bool { return strings.Contains(field, word) }) {
			missing = append(missing, word)
		}
	}
	return missing
}

func containsIssueWords(body []byte, words []string) bool {
	for _, word := range words {
		if !bytes.Contains(body, []byte(word)) {
			return false
		}
	}
	return true
}

//nolint:gochecknoglobals // A read-only table lets body search reuse one UTF-8 buffer.
var issueASCIILower = func() [utf8.RuneSelf]byte {
	var table [utf8.RuneSelf]byte
	for i := range table {
		table[i] = byte(i)
		if i >= 'A' && i <= 'Z' {
			table[i] += 'a' - 'A'
		}
	}
	return table
}()

func foldIssueBody(dst, body []byte) []byte {
	dst = slices.Grow(dst, len(body))[:len(body)]
	for i, b := range body {
		if b >= utf8.RuneSelf {
			return append(dst[:0], strings.ToLower(string(body))...)
		}
		dst[i] = issueASCIILower[b]
	}
	return dst
}
