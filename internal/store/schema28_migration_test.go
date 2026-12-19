package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestMilestoneMembershipSchema28Upgrade(t *testing.T) {
	path, fixture := migrationFixturePath(t, 27)
	source := pool(path, "ro", testOptions(), 1)
	rows, err := source.QueryContext(t.Context(), `SELECT id,json_extract(value,'$.milestone') FROM issues WHERE json_extract(value,'$.milestone') IS NOT NULL ORDER BY id`)
	requireOK(t, err)
	legacy := map[int64]int64{}
	for rows.Next() {
		var id, parent int64
		requireOK(t, rows.Scan(&id, &parent))
		legacy[id] = parent
	}
	requireOK(t, rows.Err())
	requireOK(t, rows.Close())
	requireOK(t, source.Close())
	if len(legacy) != 2 {
		t.Fatal("released fixture lacks member and nested parent", legacy)
	}
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	requireOK(t, checkSchema(t.Context(), s.readers, Schema))
	assertMigrationRecords(t, s, fixture)
	for id, parent := range legacy {
		v, err := s.Issue(t.Context(), id)
		requireOK(t, err)
		if !reflect.DeepEqual(v.Milestones, []int64{parent}) {
			t.Fatal("membership migration lost data", v)
		}
		if v.Kind == model.IssueManual {
			page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{Milestone: parent, Limit: 10})
			requireOK(t, err)
			if page.Total != 1 || page.Issues[0].ID != id {
				t.Fatal("migrated membership not queryable", page)
			}
		}
	}
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM issues WHERE json_type(value,'$.milestone') IS NOT NULL OR json_type(value,'$.milestones') IS NOT NULL`).Scan(&count))
	if count != 0 {
		t.Fatal("membership retained in JSON", count)
	}
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM issue_milestones`).Scan(&count))
	if count != len(legacy) {
		t.Fatal("migration invented/lost links", count)
	}
}

func TestMilestoneMembershipSchema28Rollback(t *testing.T) {
	path, fixture := migrationFixturePath(t, 27)
	target := currentSchema()
	step := target.migrations[27]
	target.migrations[27] = schemaMigration{baseline: step.baseline, apply: func(ctx context.Context, tx *sql.Tx) error {
		if err := step.apply(ctx, tx); err != nil {
			return err
		}
		return errors.New("injected membership migration failure")
	}}
	if s, err := open(t.Context(), path, testOptions(), target); err == nil {
		requireOK(t, s.Close())
		t.Fatal("failed migration committed")
	}
	s, err := open(t.Context(), path, testOptions(), schemaDefinition{number: 27, baseline: baseline27})
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	assertMigrationRecords(t, s, fixture)
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_master WHERE name='issue_milestones'`).Scan(&count))
	if count != 0 {
		t.Fatal("rollback retained table")
	}
}

func TestMilestoneMigrationNamesInvalidLink(t *testing.T) {
	for _, link := range []int64{-1, 93, 999999} {
		t.Run(fmt.Sprint(link), func(t *testing.T) {
			path, _ := migrationFixturePath(t, 27)
			source := pool(path, "rw", testOptions(), 1)
			_, err := source.ExecContext(t.Context(), `UPDATE issues SET value=json_set(value,'$.milestone',?) WHERE id=93`, link)
			requireOK(t, err)
			requireOK(t, source.Close())
			s, err := Open(t.Context(), path, testOptions())
			if err == nil {
				s.Close()
				t.Fatal("invalid link migrated")
			}
			p := publicerr.Classify(err)
			if p.Code() != publicerr.InvalidInput || !strings.Contains(p.Reason(), "Issue #93") || !strings.Contains(p.Detail, fmt.Sprint(link)) || p.Remedy() != "Open the database with the previous release, clear or correct the milestone of issue #93, then upgrade." {
				t.Fatal("migration refusal lost issue/link/remedy", p)
			}
			// A refusal leaves the released database usable for repair.
			old, err := open(t.Context(), path, testOptions(), schemaDefinition{number: 27, baseline: baseline27})
			requireOK(t, err)
			requireOK(t, old.Close())
		})
	}
}
