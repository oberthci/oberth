package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestDesignAPIMeasure(t *testing.T) {
	if os.Getenv("OBERTH_DESIGNAPI_MEASURE") != "1" {
		return
	}
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.sqlite")
	s, err := Create(ctx, path, testOptions())
	requireOK(t, err)
	tx, err := s.writer.BeginTx(ctx, nil)
	requireOK(t, err)
	exec := func(q string, args ...any) { _, e := tx.ExecContext(ctx, q, args...); requireOK(t, e) }
	exec(`INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://oberth.ci','source')`)
	for i := 1; i <= 32; i++ {
		name := fmt.Sprintf("team/repo%d", i)
		if i == 1 {
			name = "team/repo"
		}
		exec(`INSERT INTO repositories(id,upstream,name,canonical) VALUES(?,'origin',?,?)`, i, name, "origin/"+name)
	}
	now := s.options.Clock()
	admission := `{"workflow":{"metadata":{"annotations":{"payload":"` + strings.Repeat("x", 300000) + `"}}},"plan":{"exact":true,"entries":[{"path":"build","name":"build"}]}}`
	for i := 1; i <= 860; i++ {
		seedServerRun(exec, i, now, admission)
		if i%5 != 1 {
			exec(`UPDATE runs SET summary=json_set(summary,'$.finished_at',?) WHERE sequence=?`, now.UTC().Format(time.RFC3339Nano), i)
		}
	}
	for id := int64(1); id <= 2100; id++ {
		v := listTimeIssue(id, now)
		if v.State == model.IssueClosed {
			v.ClosedAt = new(v.UpdatedAt)
		}
		exec(`INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,?,?,?,?)`, id, v.Upstream, v.Repo, v.State, encode(v))
	}
	seedFixtureMemberships(t, tx)
	requireOK(t, tx.Commit())
	requireOK(t, s.Close())
	fi, err := os.Stat(path)
	requireOK(t, err)
	t.Logf("fixture bytes=%d issues=2100 runs=860", fi.Size())
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	reads := []struct {
		name string
		read func(*Store) error
	}{
		{"issue/open", func(s *Store) error {
			_, e := s.ScopedIssues(ctx, scope, model.IssueFilter{State: "open", Limit: 50, Workspace: true})
			return e
		}},
		{"issue/closed", func(s *Store) error {
			_, e := s.ScopedIssues(ctx, scope, model.IssueFilter{View: "closed", Limit: 50})
			return e
		}},
		{"issue/metadata-query", func(s *Store) error {
			_, e := s.ScopedIssues(ctx, scope, model.IssueFilter{Query: "Invented", State: "open", Limit: 50})
			return e
		}},
		{"issue/body-query", func(s *Store) error {
			_, e := s.ScopedIssues(ctx, scope, model.IssueFilter{Query: "description", State: "open", Limit: 50})
			return e
		}},
		{"issue/no-match", func(s *Store) error {
			_, e := s.ScopedIssues(ctx, scope, model.IssueFilter{Query: "absent", State: "open", Limit: 50})
			return e
		}},
	}
	runCases := []struct {
		name   string
		filter stateport.RunListFilter
	}{
		{"run/all", stateport.RunListFilter{}},
		{"run/running", stateport.RunListFilter{View: "running"}},
		{"run/passed-today", stateport.RunListFilter{View: "passed-today", TodaySince: now.Add(-time.Hour)}},
		{"run/repo+search", stateport.RunListFilter{View: "all", SelectedRepos: []string{"origin/team/repo"}, Branch: "main", Words: "000"}},
	}
	for _, r := range runCases {
		r.filter.Limit = 50
		reads = append(reads, struct {
			name string
			read func(*Store) error
		}{r.name, func(s *Store) error {
			_, e := s.ReadRunList(ctx, r.filter, func(stateport.Run) bool { return false })
			return e
		}})

	}
	for _, r := range reads {
		var elapsed []time.Duration
		for range 3 {
			s, e := Open(ctx, path, testOptions())
			requireOK(t, e)
			start := time.Now() //nolint:forbidigo // Measure the real read latency.
			requireOK(t, r.read(s))
			elapsed = append(elapsed, time.Since(start)) //nolint:forbidigo // Record the real read latency.
			start = time.Now()                           //nolint:forbidigo // Measure the real read latency.
			requireOK(t, r.read(s))
			elapsed = append(elapsed, time.Since(start)) //nolint:forbidigo // Record the real read latency.
			requireOK(t, s.Close())
		}
		t.Logf("%s first/warm pairs %v", r.name, elapsed)
	}
}
