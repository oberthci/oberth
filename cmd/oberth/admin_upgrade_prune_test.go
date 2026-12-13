package main

import (
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAdministratorSelectedBeforeKeyReadExplainsRotation(t *testing.T) {
	for _, verb := range []string{"fetch", "push"} {
		t.Run(verb, func(t *testing.T) {
			x := newAdminGitFixture(t)
			app := x.app
			app.env = func(string) string { return "" }
			app.in, app.out, app.diagnostic = strings.NewReader(""), io.Discard, io.Discard
			dir := filepath.Dir(installedProfile(t, app).AdminKey)
			args := adminPackArguments()
			if verb == "push" {
				args[len(args)-2] = "git-receive-pack"
			}
			cfg, selected, err := app.configureGitSSH(filepath.Join(dir, "ssh.config"), args)
			if err != nil {
				t.Fatal(err)
			}
			cfg.Now, cfg.Scratch = app.config.Time, dir
			m := installer.Maintenance{Engine: x.install.session.engine, Options: x.install.session.options}
			plan := planSignedFixture(t, &x.install)
			if _, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err != nil {
				t.Fatal(err)
			}
			if fileExists(selected.key) {
				t.Fatal("fixture did not prune the selected key")
			}
			failure := publicerr.Classify(app.administratorGitProblem(app.streamGitSSH(t.Context(), cfg), selected, cfg))
			if failure.Reason() != "Upgrade changed the administrator key." {
				t.Fatalf("selected key pruned before read: reason=%q remedy=%q", failure.Reason(), failure.Remedy())
			}
		})
	}
}

func TestAdministratorRotationKeepsOtherFailures(t *testing.T) {
	x := newAdminGitFixture(t)
	app := x.app
	app.env = func(string) string { return "" }
	dir := filepath.Dir(installedProfile(t, app).AdminKey)
	cfg, selected, err := app.configureGitSSH(filepath.Join(dir, "ssh.config"), adminPackArguments())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Scratch = dir
	local := publicerr.New(publicerr.Unavailable, gitssh.PushLocalRefusal, gitssh.PushLocalRemedy, nil)
	if got := app.administratorGitProblem(local, selected, cfg); !errors.Is(got, local) {
		t.Fatal("unchanged key hid local failure")
	}
	m := installer.Maintenance{Engine: x.install.session.engine, Options: x.install.session.options}
	plan := planSignedFixture(t, &x.install)
	if _, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	for _, failure := range []error{
		nil,
		publicerr.New(publicerr.Unavailable, gitssh.PushUnknownRefusal, gitssh.PushUnknownRemedy, nil),
		publicerr.New(publicerr.Forbidden, gitssh.HostKeyMismatchReason, "Check the pinned host key.", nil),
	} {
		if got := app.administratorGitProblem(failure, selected, cfg); !errors.Is(got, failure) {
			t.Fatal("rotation replaced an unrelated failure")
		}
	}
	if got := app.administratorGitProblem(local, gitAdministrator{}, cfg); !errors.Is(got, local) {
		t.Fatal("unbound identity blamed on rotation")
	}
}
