package main

import (
	"bytes"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/gitssh"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfileGitIdentityUsesBoundProfile(t *testing.T) {
	for _, uplink := range []bool{false, true} {
		command, _ := bindingRepoCommand(t, uplink)
		dir := filepath.Join(command.app.base, "install")
		profile, _, err := client.SelectedProfile(command.app.base, "install")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Remove(filepath.Join(command.app.base, "current")); err != nil {
			t.Fatal(err)
		}
		if err = os.Symlink("unrelated", filepath.Join(command.app.base, "current")); err != nil {
			t.Fatal(err)
		}
		want := profile.AdminKey
		if uplink {
			want = filepath.Join(dir, client.UplinkPushKeyFile)
		}
		if got, _, err := command.app.profileGitIdentity(dir); err != nil || got != want {
			t.Fatal("Git used a different profile or identity kind", got, want, err)
		}
		checkPackProfileIdentity(t, command.app, dir, want)
		if err = os.Remove(filepath.Join(dir, "installation.json")); err != nil {
			t.Fatal(err)
		}
		if _, _, err = command.app.profileGitIdentity(dir); err == nil {
			t.Fatal("missing bound profile did not refuse")
		}
	}
}

func checkPackProfileIdentity(t *testing.T, app application, dir, want string) {
	t.Helper()
	path := filepath.Join(dir, "ssh.config")
	data := sshConfiguration(sshConnection{Host: "oberth.local", User: "git", Port: "2222", Key: filepath.Join(dir, "stale.key"), Hosts: filepath.Join(dir, "known_hosts")})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"git-upload-pack", "git-receive-pack"} {
		cfg, _, err := app.configureGitSSH(path, []string{"--pack", "git@oberth.local", verb, "/origin/team/widget.git"})
		if err != nil || cfg.Identity != want {
			t.Fatal("pack command did not refresh the bound identity", cfg.Identity, want, err)
		}
	}
}

func TestGitSSHPackStandaloneSidecar(t *testing.T) {
	command, _ := bindingRepoCommand(t, false)
	dir := t.TempDir()
	path, key, hosts := filepath.Join(dir, "ssh.config"), filepath.Join(dir, "operator.key"), filepath.Join(dir, "known_hosts")
	data := sshConfiguration(sshConnection{Host: "oberth.local", User: "git", Port: "2222", Key: key, Hosts: hosts})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"git-upload-pack", "git-receive-pack"} {
		cfg, _, err := command.app.configureGitSSH(path, []string{"--pack", "git@oberth.local", verb, "/origin/team/widget.git"})
		if err != nil || cfg.Identity != key || cfg.KnownHosts != hosts || cfg.Port != "2222" {
			t.Fatal("standalone pack command lost its explicit connection", cfg, err)
		}
	}
	// An invalid installation record cannot downgrade to standalone credentials.
	profile := filepath.Join(dir, "installation.json")
	if err := os.WriteFile(profile, []byte("invalid profile"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--pack", "git@oberth.local", "git-receive-pack", "/origin/team/widget.git"}
	if _, _, err := command.app.configureGitSSH(path, args); err == nil {
		t.Fatal("invalid profile fell back to the sidecar identity")
	}
	if err := os.Remove(profile); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-profile", profile); err != nil {
		t.Fatal(err)
	}
	if _, _, err := command.app.configureGitSSH(path, args); err == nil {
		t.Fatal("dangling profile link fell back to the sidecar identity")
	}
}

func TestGitExecutableEntriesRefuseMalformedInvocations(t *testing.T) {
	for _, argv := range [][]string{{"/hooks/pre-receive", "extra"}, {"/hooks/reference-transaction"}, {"oberth", "git-ssh"}, {"/private/git-ssh", "--unexpected"}} {
		t.Run(filepath.Base(argv[0])+strings.Join(argv[1:], "-"), func(t *testing.T) {
			var out, diagnostic bytes.Buffer
			app := application{in: strings.NewReader(""), out: &out, diagnostic: &diagnostic, env: func(string) string { return "" }}
			if code := app.runBinary(t.Context(), argv); code == 0 {
				t.Fatal("malformed Git entry succeeded", argv)
			}
			if out.Len() != 0 {
				t.Fatal("Git entry wrote CLI output into the Git protocol")
			}
		})
	}
}

func TestGitSSHRequiresExplicitConfigOrServerEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ssh.config")
	if err := os.WriteFile(path, []byte("unread config"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"absent", "explicit", "server"} {
		t.Run(mode, func(t *testing.T) { checkGitSSHConfigSource(t, path, mode) })
	}
}

func checkGitSSHConfigSource(t *testing.T, path, mode string) {
	t.Helper()
	app, _, diagnostic := fixture(t, fake.Bindings())
	args := []string{filepath.Join(filepath.Dir(path), "git-ssh")}
	want := "Git SSH file permissions are unsafe."
	if mode == "explicit" {
		args = append(args, "--config", path)
	}
	if mode == "server" {
		want = "Server state permissions are unsafe."
		app.env = func(key string) string {
			if key == gitssh.ConfigEnvironment {
				return path
			}
			return ""
		}
	}
	if mode == "absent" {
		want = "Git SSH configuration is invalid."
	}
	args = append(args, "git@oberth.local", "git-upload-pack '/origin/team/widget.git'")
	if code := app.runBinary(t.Context(), args); code != 1 || !strings.Contains(diagnostic.String(), want) {
		t.Fatal("implicit config or explicit source lost", code, diagnostic.String())
	}
}
