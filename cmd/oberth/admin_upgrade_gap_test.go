package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/installer"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	ktest "k8s.io/client-go/testing"
)

func TestAdministratorGitUpgradeUsesOldThenReadyKey(t *testing.T) {
	x := newAdminGitFixture(t)
	x.app.env = func(string) string { return "" }
	x.app.config.Now = time.Now //nolint:forbidigo // Real SSH sockets require wall-clock deadlines.
	old := installedProfile(t, x.app)
	oldFetch := func() {
		t.Helper()
		cfg, pending, err := x.app.configureGitSSH(filepath.Join(filepath.Dir(old.AdminKey), "ssh.config"), adminPackArguments())
		if err != nil || !pending.pending || cfg.Identity != old.AdminKey {
			t.Fatal("pending handoff stopped selecting the working old key", pending, err)
		}
		x.git.Git(t, x.app.directory, "fetch", "oberth", "main")
	}
	x.install.session.engine.Cluster.Client.(*kubefake.Clientset).PrependReactor("update", "secrets", func(action ktest.Action) (bool, runtime.Object, error) {
		if action.(ktest.UpdateAction).GetObject().(*core.Secret).Name == "oberth-admin" {
			oldFetch()
		}
		return false, nil, nil
	})
	ready := x.install.session.engine.CheckEndpoint
	x.install.session.engine.CheckEndpoint = func(ctx context.Context, p installer.Profile) error {
		if err := ready(ctx, p); err != nil {
			return err
		}
		assertAdministratorGapMessage(t, ctx, x, old)
		return nil
	}
	m := installer.Maintenance{Engine: x.install.session.engine, Options: x.install.session.options}
	plan := planSignedFixture(t, &x.install)
	_, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), func(phase installer.Phase) error {
		if phase == installer.Installing {
			oldFetch()
		}
		if phase == installer.Endpoint {
			current := installedProfile(t, x.app)
			if current.BootstrapPending || current.AdminKey == old.AdminKey || profileHelper(t, x.app).Identity != current.AdminKey {
				t.Fatal("ready replacement left the old Git identity active")
			}
			x.git.Git(t, x.app.directory, "fetch", "oberth", "main")
			assertAdminGitKeyRefused(t, x.listener, x.host, x.oldSigner)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func adminPackArguments() []string {
	return []string{"--pack", "git@127.0.0.1", "git-upload-pack", "/" + gittest.Repository + ".git"}
}

func assertAdministratorGapMessage(t *testing.T, ctx context.Context, x adminGitFixture, old installer.Profile) {
	t.Helper()
	var output, diagnostic bytes.Buffer
	app := x.app
	app.in, app.out, app.diagnostic = strings.NewReader(""), &output, &diagnostic
	path := filepath.Join(filepath.Dir(old.AdminKey), "ssh.config")
	for verb, service := range map[string]string{"fetch": "git-upload-pack", "push": "git-receive-pack"} {
		args := append([]string{"--config", path}, adminPackArguments()...)
		args[len(args)-2] = service
		diagnostic.Reset()
		want := "Administrator upgrade has not completed.\nComplete the upgrade, then " + verb + " again.\n"
		if code := app.gitSSH(ctx, args); code != 1 || diagnostic.String() != want || output.Len() != 0 {
			t.Fatal("known handoff did not explain its refusal", code, diagnostic.String())
		}
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	wrong := filepath.Join(dir, "wrong.key")
	if err := generateServerKey(wrong); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := app.configureGitSSH(path, adminPackArguments())
	if err != nil {
		t.Fatal(err)
	}
	data := sshConfiguration(sshConnection{Host: cfg.Host, User: cfg.User, Port: cfg.Port, Key: wrong, Hosts: cfg.KnownHosts})
	wrongConfig := filepath.Join(filepath.Dir(path), "wrong.config")
	if err = os.WriteFile(wrongConfig, data, 0600); err != nil {
		t.Fatal(err)
	}
	diagnostic.Reset()
	args := []string{"--config", wrongConfig, "git@127.0.0.1", "git-upload-pack '/" + gittest.Repository + ".git'"}
	if code := app.gitSSH(ctx, args); code != 1 || !strings.Contains(diagnostic.String(), gitssh.ReasonIdentityRefused) || strings.Contains(diagnostic.String(), "upgrade") {
		t.Fatal("a genuinely wrong key was blamed on the upgrade", code, diagnostic.String())
	}
}
