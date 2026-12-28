package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueUpdateRejectsEmptyOrStaleBodyGuard(t *testing.T) {
	f := exportInstallation(t, composeBinary(t))
	ctx := t.Context()
	app := portableApp(t, f)
	app.env = func(k string) string {
		if k == "OBERTH_URL" {
			return f.config.Public.URL
		}
		return ""
	}
	db := f.owners.c.store
	for _, guard := range []string{strings.Repeat("0", 64), ""} {
		issue, err := db.CreateIssue(ctx, stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "test", Upstream: "origin", Body: "concurrent edit"})
		if err != nil {
			t.Fatal(err)
		}
		var out, diagnostic bytes.Buffer
		app.out, app.diagnostic = &out, &diagnostic
		code := app.run(ctx, []string{"issue", "update", fmt.Sprint(issue.ID), "--body", "my stale draft", "--expected-body-sha256", guard})
		updated, err := db.Issue(ctx, issue.ID)
		if err != nil {
			t.Fatal(err)
		}
		if code == 0 || updated.Body != issue.Body || updated.Revision != issue.Revision {
			t.Fatal("supplied body precondition treated as unconditional edit")
		}
	}
}
