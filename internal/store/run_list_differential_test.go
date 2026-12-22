package store

import (
	"database/sql"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunListQueryDifferential(t *testing.T) {
	s, repos := listDifferentialFixture(t)
	now := s.options.Clock()
	scopes := [][]string{nil, {}, repos[:2], repos}
	selectors := listDifferentialSelectors(now)
	paging := []struct {
		before int64
		cursor string
		newer  bool
		limit  int
	}{{0, "", false, 3}, {25, "", false, 1}, {25, "", true, 3}, {0, "diff-25", false, 3}, {30, "diff-25", true, 100}}
	for flags := range 64 {
		t.Run(fmt.Sprintf("flags=%d", flags), func(t *testing.T) {
			t.Parallel()
			for i, page := range paging {
				// Keep every mode/cursor combination; rotate scope and metadata
				// rather than multiplying independent coverage dimensions.
				f := selectors[(flags+i)%len(selectors)]
				f.Repositories = scopes[(flags+i)%len(scopes)]
				f.Latest = flags&1 != 0
				f.LatestRepository = flags&2 != 0
				f.CurrentRefs = flags&4 != 0
				f.Active = flags&8 != 0
				f.SkipResumed = flags&16 != 0
				if flags&32 != 0 {
					f.HoldFinishedSince = new(now.Add(-time.Hour))
				}
				f.Before, f.Cursor, f.Newer, f.Limit = page.before, page.cursor, page.newer, page.limit
				checkRunListDifferential(t, s, f)
			}
		})
	}
	t.Logf("old/new comparisons=%d; every mode and cursor, with rotating scopes and metadata", 64*len(paging))
}

func checkRunListDifferential(t *testing.T, s *Store, f stateport.RunFilter) {
	t.Helper()
	before := f.Before
	if f.Cursor != "" {
		tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
		requireOK(t, err)
		seq, err := runCursor(t.Context(), tx, f)
		requireOK(t, tx.Rollback())
		if err != nil {
			_, _, gotErr := s.readRunPage(t.Context(), f)
			if gotErr == nil {
				t.Fatalf("cursor outside scope was accepted: %+v", f)
			}
			return
		}
		if before == 0 || seq < before {
			before = seq
		}
	}
	q, args := originalRunListQuery(f, before)
	want := differentialHistory(t, s, q, args)
	if f.Newer {
		slices.Reverse(want)
	}
	got, _, err := s.readRunPage(t.Context(), f)
	requireOK(t, err)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filter=%+v\nold=%+v\nnew=%+v", f, want, got)
	}
}

func differentialHistory(t *testing.T, s *Store, q string, args []any) []stateport.Run {
	t.Helper()
	rows, err := s.readers.QueryContext(t.Context(), q, args...)
	requireOK(t, err)
	result := make([]stateport.Run, 0)
	for rows.Next() {
		r, _, err := scanHistory(rows)
		requireOK(t, err)
		result = append(result, r)
	}
	requireOK(t, rows.Err())
	requireOK(t, rows.Close())
	return result
}

func listDifferentialSelectors(now time.Time) []stateport.RunFilter {
	return []stateport.RunFilter{
		{}, {Status: stepmodel.RunPassed}, {Status: stepmodel.RunFailed},
		{CommitSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, {CommitSHA: "missing"},
		{Ref: "refs/heads/main"}, {RefGlob: "refs/heads/*"}, {Actor: "operator"},
		{Trigger: model.TriggerBranch}, {Since: now.Add(-time.Hour)},
		{Until: new(now.Add(-time.Minute))}, {AfterSequence: 15},
		{Status: stepmodel.RunPassed, CommitSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Ref: "refs/heads/main", RefGlob: "refs/heads/*", Actor: "operator", Trigger: model.TriggerBranch, Since: now.Add(-time.Hour), Until: new(now.Add(time.Hour)), AfterSequence: 15},
	}
}

func listDifferentialFixture(t *testing.T) (*Store, []string) {
	t.Helper()
	s := testStore(t)
	seed, _ := accepted(t, s, "diff-seed")
	repos := []string{seed.Repo, "origin/team/second", "origin/team/private"}
	for _, repo := range repos[1:] {
		_, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, repo)
		requireOK(t, err)
	}
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	for i := range 54 {
		repo, ref := repos[(i/3)%3], []string{"refs/heads/main", "refs/heads/topic", "refs/tags/v1"}[i%3]
		status := []string{"queued", "running", "passed", "failed", "cancelled", "rejected"}[(i/9)%6]
		// Duplicate refs, hidden repositories, unreceived/deleted refs, terminal and
		// active runs, fractional timestamp edges, withheld and resumed rows.
		origin := fmt.Sprintf(`{"actor":"%s","trigger":"branch","resumed_from":"%s"}`, []string{"operator", "other"}[i%2], []string{"", "prior"}[(i/3)%2])
		created := seed.CreatedAt.Add(-time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		finish := seed.CreatedAt.Add(-time.Duration(i%3) * time.Hour).Format(time.RFC3339Nano)
		_, err = tx.ExecContext(t.Context(), `INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,admission,step_count,steps_planned_exact,steps_pending)
  SELECT ?,repositories.id,?,?,?, ?,json_set(runs.summary,'$.id',?,'$.repo',repositories.canonical,'$.ref',?,'$.status',?,'$.created_at',?,'$.finished_at',?,'$.failure',json('{"failed_step":"build"}')),json_set(runs.admission,'$.plan.entries[0].credential_reason','credentials withheld'),1,1,1
  FROM repositories JOIN runs ON runs.id=? WHERE repositories.canonical=?`, fmt.Sprintf("diff-%d", i), ref, status, i%2, origin, fmt.Sprintf("diff-%d", i), ref, status, created, finish, seed.ID, repo)
		requireOK(t, err)
	}
	for _, repo := range repos {
		var repoID int64
		requireOK(t, tx.QueryRowContext(t.Context(), "SELECT id FROM repositories WHERE canonical=?", repo).Scan(&repoID))
		requireOK(t, indexReceivedHeads(t.Context(), tx, receivedIndexEntry{repoID: repoID, ref: "refs/heads/main", object: seed.ObjectSHA}))
		requireOK(t, indexReceivedHeads(t.Context(), tx, receivedIndexEntry{repoID: repoID, ref: "refs/tags/v1"}))
	}
	requireOK(t, tx.Commit())
	return s, repos
}

func TestRunListFilterPresencePairs(t *testing.T) {
	s, _ := listDifferentialFixture(t)
	now := s.options.Clock()
	const all = 1<<15 - 1
	masks := []int{0, all}
	for bit := range 15 {
		masks = append(masks, 1<<bit, all&^(1<<bit))
		for other := bit + 1; other < 15; other++ {
			masks = append(masks, 1<<bit|1<<other)
		}
	}
	for _, mask := range masks {
		t.Run(fmt.Sprintf("mask=%d", mask), func(t *testing.T) {
			t.Parallel()
			f := stateport.RunFilter{Limit: 3, Latest: mask&1 != 0, LatestRepository: mask&2 != 0, CurrentRefs: mask&4 != 0, Active: mask&8 != 0, SkipResumed: mask&16 != 0}
			if mask&32 != 0 {
				f.HoldFinishedSince = new(now.Add(-time.Hour))
			}
			listPresenceMetadata(&f, mask, now)
			checkRunListDifferential(t, s, f)
		})
	}
	t.Logf("%d old/new comparisons: each filter alone, every pair, all filters, and each omission", len(masks))
}

func TestRunListHistoricalProjectionDifferential(t *testing.T) {
	s := testStore(t)
	seed, _ := accepted(t, s, "historical-projection")
	bodies := []any{nil, "", "{", "{}", "null", "[]", `{"plan":{"entries":"bad"},"source_bindings":{}}`,
		`{"plan":{"entries":[{"plan_path":"build","name":"a"},{"plan_path":"build","name":"b"}]}}`,
		`{"plan":{"entries":[{"plan_path":"build","credential_reason":"credentials withheld"}]}}`,
		`{"source_bindings":[{"descriptor":{"kind":"main"},"export":{"$payload":"absent"}}]}`,
		`{"plan":{"entries":[{"plan_path":"unrelated","credential_reason":"credentials withheld"},{"plan_path":"build","name":"build"}]}}`,
		`{"plan":{"entries":[{"plan_path":"","name":"root"},{"plan_path":"other","credential_reason":0}]}}`,
		`{"plan":{"entries":{"one":{"credential_reason":"credentials withheld"},"two":{"plan_path":"build"}}}}`,
		`{"plan":{"entries":"{\"credential_reason\":\"credentials withheld\"}"}}`,
		`{"plan":{"entries":[{"plan_path":"other","plan_path":"build","name":"first"}]} ,"plan":{"entries":[{"plan_path":"build","name":"second"}]}}`,
		`{"plan":{"entries":[{"plan_path":"other","credential_reason":{"detail":"withheld"}}]}}`,
		[]byte(`{"plan":{"entries":[]}}`), `{unquoted:1}`}
	var binaryBody []byte
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT jsonb('{"plan":{"entries":[{"credential_reason":"credentials withheld"}]}}')`).Scan(&binaryBody))
	bodies = append(bodies, binaryBody, []byte("{"), `{plan:{entries:[{credential_reason:'credentials withheld'}]}}`)
	for _, body := range bodies {
		for _, status := range []string{"failed", "passed"} {
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=?,status=?,summary=json_set(summary,'$.status',?,'$.failure',json('{"failed_step":"build"}')) WHERE id=?`, body, status, status, seed.ID)
			requireOK(t, err)
			var valid bool
			requireOK(t, s.readers.QueryRowContext(t.Context(), "SELECT coalesce(json_valid(?,10),0)", body).Scan(&valid))
			for _, f := range []stateport.RunFilter{{Limit: 10}, {Limit: 10, Latest: true}, {Limit: 10, LatestRepository: true}} {
				checkHistoricalProjection(t, s, f, status == "passed" && !valid)
			}
		}
	}
}

func checkHistoricalProjection(t *testing.T, s *Store, f stateport.RunFilter, unreadablePassed bool) {
	t.Helper()
	old, args := originalRunListQuery(f, 0)
	want, wantErr := readDifferentialHistory(t, s, old, args)
	got, _, gotErr := s.readRunPage(t.Context(), f)
	// Intended F2 difference: unreadable passed admissions used to abort the
	// page; history now preserves the saved reason/empty fallback.
	if unreadablePassed && wantErr != nil {
		requireOK(t, gotErr)
		if len(got) != 1 || got[0].ID != "historical-projection" || got[0].DisplayReason != "" {
			t.Fatalf("unreadable passed admission did not preserve history: %+v", got)
		}
		return
	}
	if (gotErr == nil) != (wantErr == nil) || gotErr == nil && !reflect.DeepEqual(got, want) {
		t.Fatalf("filter=%+v: old=%+v/%v new=%+v/%v", f, want, wantErr, got, gotErr)
	}
}

func readDifferentialHistory(t *testing.T, s *Store, q string, args []any) ([]stateport.Run, error) {
	t.Helper()
	rows, err := s.readers.QueryContext(t.Context(), q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]stateport.Run, 0)
	for rows.Next() {
		r, _, err := scanHistory(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

func listPresenceMetadata(f *stateport.RunFilter, mask int, now time.Time) {
	if mask&64 != 0 {
		f.Status = stepmodel.RunPassed
	}
	if mask&128 != 0 {
		f.CommitSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	}
	if mask&256 != 0 {
		f.Ref = "refs/heads/main"
	}
	if mask&512 != 0 {
		f.RefGlob = "refs/heads/*"
	}
	if mask&1024 != 0 {
		f.Actor = "operator"
	}
	if mask&2048 != 0 {
		f.Trigger = model.TriggerBranch
	}
	if mask&4096 != 0 {
		f.Since = now.Add(-time.Hour)
	}
	if mask&8192 != 0 {
		f.Until = new(now.Add(time.Hour))
	}
	if mask&16384 != 0 {
		f.AfterSequence = 15
	}
}

func TestRunListUnreadableAdmissionKeepsMixedPage(t *testing.T) {
	s := testStore(t)
	readable, _ := accepted(t, s, "readable-page")
	broken, _ := accepted(t, s, "broken-page")
	_, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, "origin/team/broken")
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET repo_id=(SELECT id FROM repositories WHERE canonical='origin/team/broken') WHERE id=?`, broken.ID)
	requireOK(t, err)
	original, _, err := s.readRunPage(t.Context(), stateport.RunFilter{Limit: 10})
	requireOK(t, err)
	for _, body := range []any{nil, "", "{", []byte("{"), []byte{0xff}} {
		for _, status := range []string{"passed", "failed", "running", "queued", "cancelled", "rejected"} {
			for _, reason := range []string{"", "saved reason"} {
				_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=?,status=?,summary=json_set(summary,'$.status',?,'$.display_reason',?) WHERE id=?`, body, status, status, reason, broken.ID)
				requireOK(t, err)
				for _, f := range []stateport.RunFilter{{Limit: 10}, {Limit: 10, Latest: true}, {Limit: 10, LatestRepository: true}} {
					rows, err := s.Runs(t.Context(), f)
					requireOK(t, err)
					if len(rows) != 2 || rows[0].ID != broken.ID || string(rows[0].Status) != status || rows[0].DisplayReason != reason || rows[1].ID != readable.ID || !reflect.DeepEqual(rows[1], original[1]) {
						t.Fatalf("body=%q status=%s reason=%q filter=%+v: rows=%+v", body, status, reason, f, rows)
					}
				}
			}
		}
	}
}

func TestRunListHistoricalFallbackUsesSelectedRow(t *testing.T) {
	s, _ := listDifferentialFixture(t)
	for _, id := range []string{"diff-1", "diff-25", "diff-50"} {
		var sequence int64
		var repo string
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT runs.sequence,repositories.canonical FROM runs
JOIN repositories ON repositories.id=runs.repo_id WHERE runs.id=?`, id).Scan(&sequence, &repo))
		body := fmt.Sprintf("{plan:{entries:[{credential_reason:%q}]}}", id)
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET revision=revision+1,status='passed',admission=?,summary=json_set(summary,'$.status','passed') WHERE id=?`, body, id)
		requireOK(t, err)
		f := stateport.RunFilter{Repositories: []string{repo}, Before: sequence + 1, AfterSequence: sequence - 1, Limit: 1}
		rows, err := s.Runs(t.Context(), f)
		requireOK(t, err)
		if len(rows) != 1 || rows[0].ID != id || rows[0].DisplayReason != id {
			t.Fatal("historical qualification came from another run", id, rows)
		}
		f.Repositories = []string{"origin/team/absent"}
		rows, err = s.Runs(t.Context(), f)
		requireOK(t, err)
		if len(rows) != 0 {
			t.Fatal("historical lookup escaped the selected page", rows)
		}
	}
}
