package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"path/filepath"

	"github.com/oberthci/oberth/internal/store"
)

const issueNoteMigration = "issue migrate-notes"

type issueNoteMigrationOptions struct {
	database string
	dryRun   bool
	apply    bool
}

func issueNoteMigrationFlags(o *issueNoteMigrationOptions) *flag.FlagSet {
	f := flag.NewFlagSet(issueNoteMigration, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&o.database, "database", "", "Absolute path to the stopped server's database.")
	f.BoolVar(&o.dryRun, "dry-run", false, "List candidate issue IDs and lines. This is the default.")
	f.BoolVar(&o.apply, "apply", false, "Rewrite the headers after reviewing the dry run.")
	return f
}

func (a application) migrateIssueNotes(ctx context.Context, args []string) int {
	var o issueNoteMigrationOptions
	f := issueNoteMigrationFlags(&o)
	if err := f.Parse(args); err != nil || f.NArg() != 0 || !filepath.IsAbs(o.database) || o.dryRun && o.apply {
		return a.usage([]string{"Use --database with an absolute path and choose --dry-run or --apply."})
	}
	report, err := store.MigrateIssueNotes(ctx, o.database, o.apply)
	if err != nil {
		return a.failed(err)
	}
	result := struct {
		DryRun bool                     `json:"dry_run"`
		Issues []store.IssueNoteRewrite `json:"issues"`
	}{DryRun: !o.apply, Issues: report}
	if err = json.NewEncoder(a.out).Encode(result); err != nil {
		return a.failed(err)
	}
	return 0
}
