package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestIssueMigrateNotesHelpRequiresStoppedServer(t *testing.T) {
	var out, diagnostic bytes.Buffer
	a := application{out: &out, diagnostic: &diagnostic}
	code := a.run(t.Context(), []string{"issue", "migrate-notes", "--help"})
	help := strings.Join(strings.Fields(out.String()), " ")
	if code != 0 || !strings.Contains(help, "Stop the server before preview or apply.") {
		t.Fatalf("migrate-notes help must require a stopped server for both modes: exit %d, output %q, diagnostic %q", code, out.String(), diagnostic.String())
	}
}

func TestIssueMigrateNotesDryRunApplyAndReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.sqlite")
	options := store.DefaultOptions(func() time.Time { return time.Unix(100, 0).UTC() })
	before, untouched := seedIssueNoteMigration(t, path, options)
	initialBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	preview := `{"dry_run":true,"issues":[{"id":1,"lines":[3,6,9]}]}`
	for _, flags := range [][]string{nil, {"--dry-run"}} {
		if got := runIssueNoteMigration(t, path, flags...); got != preview {
			t.Fatalf("preview = %s, want %s", got, preview)
		}
	}
	if current, err := os.ReadFile(path); err != nil || !bytes.Equal(current, initialBytes) {
		t.Fatal("dry run changed the database", err)
	}
	if got := runIssueNoteMigration(t, path, "--apply"); got != strings.Replace(preview, "true", "false", 1) {
		t.Fatalf("apply = %s", got)
	}
	if got := runIssueNoteMigration(t, path, "--apply"); got != `{"dry_run":false,"issues":[]}` {
		t.Fatalf("replay = %s", got)
	}
	before.Body = "Contact [author@node] inline.\n\n[lane]\nFirst\n\n[person@team]\nSecond\n\n[worker]\nThird"
	before.Revision++
	checkMigratedIssueBodies(t, path, options, before, untouched)
}

func seedIssueNoteMigration(t *testing.T, path string, options store.Options) (model.Issue, model.Issue) {
	t.Helper()
	db, err := store.Create(t.Context(), path, options)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	action := stateport.Action{Actor: "maintainer"}
	if err := db.RegisterKey(t.Context(), action, stateport.Key{Identity: "person@team", Fingerprint: "test-key", Kind: "operator"}); err != nil {
		t.Fatal("register fixture identity", err)
	}
	create := func(body string) model.Issue {
		v, err := db.CreateIssue(t.Context(), action, model.Issue{Title: "Sample issue", Kind: model.IssueManual, Upstream: "global", Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	return create("Contact [author@node] inline.\n\n[lane@build-node]\nFirst\n\n[person@team@build-node]\nSecond\n\n[worker@]\nThird"),
		create("Description.\n[author@node]\nInline paragraph.\n\n[person@team]\nNew note.\n\n[contact@example.test]\nAddress.")
}

func runIssueNoteMigration(t *testing.T, path string, flags ...string) string {
	t.Helper()
	var out, diagnostic bytes.Buffer
	a := application{out: &out, diagnostic: &diagnostic}
	args := append([]string{"issue", "migrate-notes", "--database", path}, flags...)
	if code := a.run(t.Context(), args); code != 0 {
		t.Fatalf("migrate notes exited %d: %s", code, diagnostic.String())
	}
	return strings.TrimSpace(out.String())
}

func checkMigratedIssueBodies(t *testing.T, path string, options store.Options, want ...model.Issue) {
	t.Helper()
	db, err := store.Open(t.Context(), path, options)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, expected := range want {
		got, err := db.Issue(t.Context(), expected.ID)
		if err != nil || !reflect.DeepEqual(got, expected) {
			t.Fatalf("issue %d = %+v, want %+v, error %v", expected.ID, got, expected, err)
		}
	}
}
