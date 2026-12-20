package store

import (
 "context"
 "strconv"
 "strings"

 "github.com/oberthci/oberth/internal/model"
)

// Match titles and compact metadata first. Only the remaining words need to
// read SQLite's body, which never becomes part of the issue facts cache.
func (l *issueList) readSearchMatches(ctx context.Context, scope issueScope) error {
 words := strings.Fields(strings.ToLower(l.filter.Query))
 if len(words) == 0 {
  return nil
 }
 pending := map[int64][]string{}
 l.searchMatches = map[int64]bool{}
 for i := range l.facts {
  f := &l.facts[i]
  if !scope.in(f) || f.malformed || !l.filter.IncludesKind(model.IssueKind(f.kind)) || l.filter.Repo != "" && l.filter.Repo != f.repo {
   continue
  }
  missing := issueSearchWords(*f, words)
  if len(missing) == 0 {
   l.searchMatches[f.id] = true
  } else {
   pending[f.id] = missing
  }
 }
 if len(pending) == 0 {
  return nil
 }
 return l.searchIssueBodies(ctx, pending)
}

func issueSearchWords(f issueFact, words []string) []string {
 fields := []string{"#"+strconv.FormatInt(f.id, 10), strings.ToLower(f.title), strings.ToLower(f.shortTitle), strings.ToLower(f.repo), strings.ToLower(strings.Join(f.labels, " "))}
 var missing []string
 for _, word := range words {
  found := false
  for _, field := range fields {
   if strings.Contains(field, word) {
    found = true
    break
   }
  }
  if !found {
   missing = append(missing, word)
  }
 }
 return missing
}

func (l *issueList) searchIssueBodies(ctx context.Context, pending map[int64][]string) error {
 const query = `SELECT i.id FROM json_each(?) p CROSS JOIN issues i ON i.id=cast(p.key AS INTEGER)
 WHERE NOT EXISTS (SELECT 1 FROM json_each(p.value) w WHERE NOT
   (CASE WHEN oberth_contains_fold(w.value,json_extract(i.value,'$.title')) THEN 1
   ELSE oberth_contains_fold(w.value,json_extract(i.value,'$.body')) END))`
 rows, err := l.tx.QueryContext(ctx, query, encode(pending))
 if err != nil {
  return databaseError(err)
 }
 defer rows.Close()
 for rows.Next() {
  var id int64
  if err := rows.Scan(&id); err != nil {
   return databaseError(err)
  }
  l.searchMatches[id] = true
 }
 return databaseError(rows.Err())
}
