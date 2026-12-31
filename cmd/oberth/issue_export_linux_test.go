package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueExportFreshInstallation(t *testing.T) {
	binary := composeBinary(t)
	path := filepath.Join(t.TempDir(), "copy.jsonl")
	input, batch := composedIssueFile(t)
	if !t.Run("source", func(t *testing.T) {
		f := exportInstallation(t, binary)
		composedIssueCommand(t, f, []string{"issue", "import", input})
		exportLiveWorkspace(t, f, path)
	}) {
		return
	}
	t.Run("fresh", func(t *testing.T) {
		f := exportInstallation(t, binary)
		args := []string{"issue", "import", path}
		composedIssueCommand(t, f, append(args, "--dry-run"))
		checkComposedImportDryRun(t, f)
		composedIssueCommand(t, f, args)
		for _, want := range batch.Records {
			checkComposedImportedIssue(t, f, want)
		}
		if !bytes.Contains(composedIssueCommand(t, f, args), []byte("already imported")) {
			t.Fatal("replay failed")
		}
		composedIssueCommand(t, f, []string{"issue", "export", "--out", path + ".new"})
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		after, err := os.ReadFile(path + ".new")
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("fresh import changed exported data", err)
		}
		for _, value := range []string{`"verify_live":true`, `"due":"2027-01-30"`, `"labels":["blue"]`, `"milestones":[`, `"closer":"operator"`, `"branch":"refs/heads/topic"`} {
			if !bytes.Contains(before, []byte(value)) {
				t.Fatal("lost", value)
			}
		}
		if bytes.Contains(before, []byte("excluded")) {
			t.Fatal("scope included unrelated issue")
		}
	})
}

func exportLiveWorkspace(t *testing.T, f *composedFixture, path string) {
	t.Helper()
	seedExportWorkspace(t, f)
	_, err := f.owners.c.store.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "verify", Upstream: "origin", VerifyLive: true})
	if err != nil {
		t.Fatal(err)
	}
	out := composedIssueCommand(t, f, []string{"issue", "export", "--out", path, "--upstream", "origin"})
	if !bytes.Contains(out, []byte("schema 36")) {
		t.Fatal("missing verification import notice", string(out))
	}
}

func exportInstallation(t *testing.T, binary string) *composedFixture {
	t.Helper()
	f := composeFixture(t, binary)
	f.prepareCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	t.Cleanup(cancel)
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	return f
}

func seedExportWorkspace(t *testing.T, f *composedFixture) {
	t.Helper()
	db := f.owners.c.store
	action := stateport.Action{Actor: "operator"}
	root, err := db.CreateIssue(t.Context(), action, model.Issue{Kind: model.IssueMilestone, Title: "Root", Due: "2027-01-30"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := db.CreateIssue(t.Context(), action, model.Issue{Kind: model.IssueManual, Title: "Native", Upstream: "origin", Repo: "origin/team/repo", Branch: "topic", Labels: []string{"blue"}, Milestones: []int64{root.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CloseIssue(t.Context(), action, stateport.IssueClose{ID: child.ID, Revision: child.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = db.CreateIssue(t.Context(), action, model.Issue{Kind: model.IssueManual, Title: "excluded", Upstream: "other"}); err != nil {
		t.Fatal(err)
	}
}

func TestIssueExportDistinguishesOmittedAndBlankUpstream(t *testing.T) {
	f := exportInstallation(t, composeBinary(t))
	seedExportWorkspace(t, f)
	app := portableApp(t, f)
	app.env = func(k string) string {
		if k == "OBERTH_URL" {
			return f.config.Public.URL
		}
		return ""
	}
	for _, tc := range []struct {
		flags       []string
		refuse, all bool
	}{
		{nil, false, true},
		{[]string{"--upstream", "origin"}, false, false},
		{[]string{"--upstream", ""}, true, false},
		{[]string{"--upstream="}, true, false},
	} {
		var output, diagnostic bytes.Buffer
		app.out, app.diagnostic = &output, &diagnostic
		path := filepath.Join(t.TempDir(), "copy.jsonl")
		code := app.run(t.Context(), append([]string{"issue", "export", "--out", path}, tc.flags...))
		raw, err := os.ReadFile(path)
		if tc.refuse {
			if code == 0 || !os.IsNotExist(err) || !bytes.Contains(diagnostic.Bytes(), []byte("valid upstream name")) {
				t.Fatalf("blank upstream exported issues: %v %v", code, err)
			}
		} else if code != 0 || err != nil || bytes.Contains(raw, []byte("excluded")) != tc.all {
			t.Fatalf("unexpected scope for %v: %v %s", tc.flags, err, diagnostic.String())
		}
	}
}
