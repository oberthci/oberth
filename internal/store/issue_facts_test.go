package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"
)

const legacyIssueFactColumns = `SELECT id, revision, upstream, repo, state, priority, ok,
 CASE WHEN ok THEN json_extract(value,'$.kind') END,
 CASE WHEN ok THEN julianday(json_extract(value,'$.updated_at')) END,
 CASE WHEN ok THEN json_extract(value,'$.branch') END,
 CASE WHEN ok THEN json_extract(value,'$.updated_at') END,
 CASE WHEN ok THEN max(julianday(json_extract(value,'$.created_at')),coalesce(julianday(json_extract(value,'$.reopened_at')),0)) END,
 CASE WHEN ok THEN json_extract(value,'$.released_in') END,
 ` + issueMembershipJSON + `,
 CASE WHEN ok THEN coalesce(json_extract(value,'$.labels'),'[]') END,
 CASE WHEN ok THEN json_extract(value,'$.closed_at') END,
 CASE WHEN ok THEN json_extract(value,'$.title') END,
 CASE WHEN ok THEN json_extract(value,'$.short_title') END
FROM (SELECT id, revision, upstream, repo, state, priority, value,
 typeof(upstream)='text' AND typeof(repo)='text' AND typeof(state)='text' AND json_valid(value) AS ok FROM issues`

// readLegacyIssueFacts is the unchanged baseline, including its materialization rules.
func readLegacyIssueFacts(ctx context.Context, tx *sql.Tx, ids []int64) ([]issueFact, error) {
	query, args := legacyIssueFactColumns+`) AS i`, []any{}
	if ids != nil {
		query = legacyIssueFactColumns + ` WHERE id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)) AS i`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	rows, err := tx.QueryContext(ctx, query+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	facts := []issueFact{}
	for rows.Next() {
		var f issueFact
		var ok bool
		var kind, branch, updated, releasedIn, labels, closed, title, shortTitle any
		var memberships string
		if err := rows.Scan(&f.id, &f.revision, &f.upstream, &f.repo, &f.state, &f.priority, &ok, &kind, &f.updated, &branch, &updated, &f.floor, &releasedIn, &memberships, &labels, &closed, &title, &shortTitle); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(memberships), &f.milestones); err != nil {
			return nil, undecodable(issueRecord, err)
		}
		if len(f.milestones) == 0 {
			f.milestones = nil
		}
		f.malformed = !ok
		f.kind, _ = kind.(string)
		f.branch, _ = branch.(string)
		f.updatedAt, _ = updated.(string)
		f.releasedIn, _ = releasedIn.(string)
		f.closedAt, _ = closed.(string)
		f.title, _ = title.(string)
		f.shortTitle, _ = shortTitle.(string)
		f.changed, _ = time.Parse(time.RFC3339Nano, f.updatedAt)
		f.closed, _ = time.Parse(time.RFC3339Nano, f.closedAt)
		labelJSON, _ := labels.(string)
		f.labelsKnown = json.Unmarshal([]byte(labelJSON), &f.labels) == nil
		facts = append(facts, f)
	}
	return facts, rows.Err()
}

func TestIssueFactsMatchLegacyQuery(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	tx, err := s.writer.BeginTx(ctx, nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	values := issueFactFixtureValues()
	for i, body := range values {
		_, err = tx.ExecContext(ctx, `INSERT INTO issues(id,revision,upstream,repo,state,priority,value) VALUES(?,2,'origin','origin/team/repo','open','medium',?)`, i+1, body)
		requireOK(t, err)
	}
	_, err = tx.ExecContext(ctx, `UPDATE issues SET upstream=x'78' WHERE id=2;
 INSERT INTO issue_milestones(issue_id,milestone_id) VALUES(8,3),(8,1),(3,5),(3,4)`)
	requireOK(t, err)
	checkReleasedIssueCandidates(t, tx)
	for _, selection := range []struct {
		name string
		ids  []int64
	}{
		{"all", nil}, {"selected", []int64{10, 5, 5, 8, 99999, 2}}, {"empty", []int64{}},
	} {
		t.Run(selection.name, func(t *testing.T) {
			want, err := readLegacyIssueFacts(ctx, tx, selection.ids)
			requireOK(t, err)
			got, err := readIssueFacts(ctx, tx, selection.ids)
			requireOK(t, err)
			if len(got) != len(want) {
				t.Fatalf("got %d facts, want %d", len(got), len(want))
			}
			for i := range want {
				if !reflect.DeepEqual(got[i], want[i]) {
					t.Fatalf("value %q: got %+v, want %+v", values[want[i].id-1], got[i], want[i])
				}
			}
		})
	}
}

func checkReleasedIssueCandidates(t *testing.T, tx *sql.Tx) {
	t.Helper()
	const legacy = `(CASE WHEN json_valid(i.value) THEN json_extract(i.value,'$.kind') END='manual'
 AND coalesce(CASE WHEN json_valid(i.value) THEN json_extract(i.value,'$.branch') END,'')!='')`
	var mismatches int
	err := tx.QueryRowContext(t.Context(), `SELECT count(*) FROM issues i WHERE ((`+releasedIssueCandidate+`) IS TRUE) <> (`+legacy+` IS TRUE)`).Scan(&mismatches)
	requireOK(t, err)
	if mismatches != 0 {
		t.Fatalf("release candidate changed on %d stored values", mismatches)
	}
}

func issueFactFixtureValues() []any {
	nested := func(depth int) string {
		return `{"unused":` + strings.Repeat("[", depth) + `0` + strings.Repeat("]", depth) + `}`
	}
	values := []any{
		`{}`, `{"kind":"manual"}`, `null`, `[]`, `7`, `"old"`, ``,
		`{"kind":"manual","work_status":"merged","work_status":6,"branch":"first","branch":"second","labels":null,"created_at":"2024-01-02T03:04:05.123456789-02:30","reopened_at":"2024-01-02T06:05:05.000499999+00:00","updated_at":"2024-01-02T03:04:05.000500000-02:30"}`,
		`{"kind":null,"kind":"manual","\u0062ranch":"escaped","branch":"plain","WORK_STATUS":"released","labels":["a",null,7,"b",{}],"updated_at":2440587.5,"created_at":true}`,
		`{"kind": {"nested" : "\u0061", "duplicate":2, "duplicate":3},"work_status":[ "x" ],"updated_at":"-4713-11-24 12:00:00","created_at":"-0001-01-01 05:30:00+05:30","labels":"[\"decoded\",null]","released_in":false}`,
		`{"branch":"a\u0000b","closed_at":"\ud800x\udc00","labels":{"a":"b"},"updated_at":"12:00:00.499999+01:00","created_at":null,"reopened_at":"2026-03-04"}`,
		`{"kind":"manual","milestone":9,"labels":["a","\ud83d\ude80",null],"created_at":"0001-01-01T00:00:00Z"}`,
		`{"kind":"manual",}`, `{kind:"manual"}`, `{"kind":"manual"} /* extra */`, `{"kind":"manual"} {}`, `{"kind":NaN}`, `{"kind":"manual","body":"bad`,
		nested(999), nested(1000), `{"kind":"a` + "\xff" + `"}`, `{"kind":"manual"}` + "\x00junk",
		[]byte(`{"kind":"manual","labels":[]}`), []byte{0x0c}, []byte("not json"),
	}
	rng := rand.New(rand.NewPCG(2569, 44))
	keys := []string{"work_status", "kind", "branch", "updated_at", "created_at", "closed_at", "reopened_at", "released_in", "labels", "milestone", "body", "other", `u\u006edefined`}
	atoms := []string{`null`, `true`, `false`, `0`, `-1`, `1e309`, `-9e-4`, `1`, `2451545.01234567`, `9223372036854775808`, `""`, `"manual"`, `"released"`, `"bad"`, `"2026-01-02T03:04:05.9995+05:45"`, `"0001-01-01"`, `"2440587.6"`, `"[]"`, `[]`, `[null,"label"]`, ` [ "label", false ] `, `{"text" : "\u0061"}`}
	for range 500 {
		var fields []string
		for range rng.IntN(2 * len(keys)) {
			fields = append(fields, fmt.Sprintf(`"%s":%s`, keys[rng.IntN(len(keys))], atoms[rng.IntN(len(atoms))]))
		}
		value := "{" + strings.Join(fields, ",") + "}"
		if rng.IntN(9) == 0 {
			value = value[:rng.IntN(len(value))]
		}
		values = append(values, value)
	}
	return values
}

func TestIssueFactQueryValidatesOnce(t *testing.T) {
	s := testStore(t)
	for _, ids := range [][]int64{nil, {3, 5}} {
		query, args := issueFactQuery(ids)
		if count := countJSONValidationOps(t, s, query, args...); count != 1 {
			t.Errorf("ids %v compile %d json_valid calls, want 1", ids, count)
		}
	}
}

func TestReleasedIssueCandidateValidatesOnce(t *testing.T) {
	s := testStore(t)
	for _, query := range []struct {
		sql  string
		args []any
	}{
		{releasedIssueIDsQuery, []any{"origin/team/repo"}},
		{releasedIssueReposQuery, nil},
	} {
		if count := countJSONValidationOps(t, s, query.sql, query.args...); count != 1 {
			t.Errorf("release candidate compiles %d json_valid calls, want 1", count)
		}
	}
}

func countJSONValidationOps(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN "+query, args...)
	requireOK(t, err)
	defer func() { _ = rows.Close() }()
	count := 0
	for rows.Next() {
		var addr, p1, p2, p3, p5 int
		var op string
		var detail, comment sql.NullString
		requireOK(t, rows.Scan(&addr, &op, &p1, &p2, &p3, &detail, &p5, &comment))
		if strings.HasPrefix(detail.String, "json_valid(") {
			count++
		}
	}
	requireOK(t, rows.Err())
	return count
}

func TestIssueFactsReadInIDOrderWithoutSort(t *testing.T) {
	s := testStore(t)
	for _, ids := range [][]int64{nil, {3, 1, 2}} {
		query, args := issueFactQuery(ids)
		rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
		requireOK(t, err)
		for rows.Next() {
			var id, parent, unused int
			var detail string
			requireOK(t, rows.Scan(&id, &parent, &unused, &detail))
			if strings.Contains(detail, "TEMP B-TREE") {
				t.Error(detail)
			}
		}
		requireOK(t, rows.Err())
		requireOK(t, rows.Close())
	}
}
