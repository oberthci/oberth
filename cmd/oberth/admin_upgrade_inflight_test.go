package main

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAdministratorGitSelectedBeforeUpgradeExplainsRotation(t *testing.T) {
	for _, completed := range []bool{false, true} {
		t.Run(map[bool]string{false: "pending", true: "activated"}[completed], func(t *testing.T) {
			administratorSelectedBeforeUpgrade(t, completed)
		})
	}
}

func administratorSelectedBeforeUpgrade(t *testing.T, completed bool) {
	t.Helper()
	x := newAdminGitFixture(t)
	release, result := delayedAdministratorGit(t, x)
	checked := false
	check := func() {
		release()
		refusal := publicerr.Classify(<-result)
		want, remedy := "Administrator upgrade has not completed.", "Complete the upgrade, then fetch again."
		if completed {
			want, remedy = "Upgrade changed the administrator key.", "Fetch again with the current profile."
		}
		if refusal.Reason() != want || refusal.Remedy() != remedy {
			t.Fatal("an in-flight old key was blamed on identity setup", refusal)
		}
		checked = true
	}
	ready := x.install.session.engine.CheckEndpoint
	x.install.session.engine.CheckEndpoint = func(ctx context.Context, p installer.Profile) error {
		if err := ready(ctx, p); err != nil {
			return err
		}
		if !completed {
			check()
		}
		return nil
	}
	m := installer.Maintenance{Engine: x.install.session.engine, Options: x.install.session.options}
	plan := planSignedFixture(t, &x.install)
	_, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), func(phase installer.Phase) error {
		if completed && phase == installer.Endpoint {
			check()
		}
		return nil
	})
	if err != nil || !checked {
		t.Fatal("upgrade did not exercise the delayed connection", err)
	}
}

// The dial barrier proves Run loaded the old private key before staging begins.
func delayedAdministratorGit(t *testing.T, x adminGitFixture) (func(), <-chan error) {
	t.Helper()
	app := x.app
	app.env = func(string) string { return "" }
	app.config.Now = time.Now //nolint:forbidigo // Real SSH sockets require wall-clock deadlines.
	app.in, app.out, app.diagnostic = strings.NewReader(""), io.Discard, io.Discard
	dir := filepath.Dir(installedProfile(t, app).AdminKey)
	cfg, selected, err := app.configureGitSSH(filepath.Join(dir, "ssh.config"), adminPackArguments())
	if err != nil || selected.pending || selected.key == "" {
		t.Fatal("fixture did not select a completed administrator", err)
	}
	cfg.Now, cfg.Scratch = app.config.Time, dir
	dialed, released, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	cfg.Dial = func(ctx context.Context, address string) (net.Conn, error) {
		close(dialed)
		select {
		case <-released:
			return (&net.Dialer{}).DialContext(ctx, "tcp", address)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	go func() {
		defer close(done)
		result <- app.administratorGitProblem(app.streamGitSSH(ctx, cfg), selected, cfg)
	}()
	t.Cleanup(func() { cancel(); <-done })
	<-dialed
	return sync.OnceFunc(func() { close(released) }), result
}
