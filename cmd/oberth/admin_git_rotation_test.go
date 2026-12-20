package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/sshserver"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"golang.org/x/crypto/ssh"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestAdminGitFetchSurvivesUpgradeRotation(t *testing.T) {
	t.Parallel()
	for _, repair := range []bool{true, false} {
		t.Run(map[bool]string{true: "helper repaired", false: "helper repair unavailable"}[repair], func(t *testing.T) {
			checkAdminGitFetchRotation(t, repair)
		})
	}
}

func checkAdminGitFetchRotation(t *testing.T, repair bool) {
	x := newAdminGitFixture(t)
	old := installedProfile(t, x.app)
	x.git.Git(t, x.app.directory, "fetch", "oberth", "main")
	if !repair {
		// The existing helper remains runnable when the upgrade cannot
		// locate its own executable to repoint it.
		x.app.executable = func() (string, error) { return "", errors.New("client path unavailable") }
		install := x.install.session
		install.app = x.app
		x.install.session.engine.GitHelper = install.repointGit
	}
	upgradeSignedFixture(t, &x.install)
	current := installedProfile(t, x.app)
	if current.AdminKey == old.AdminKey {
		t.Fatal("upgrade did not rotate the administrator key")
	}
	wantKey := current.AdminKey
	if !repair {
		wantKey = old.AdminKey
	}
	if profileHelper(t, x.app).Identity != wantKey {
		t.Fatal("fixture did not retain the expected helper identity")
	}
	assertAdminGitKeyRefused(t, x.listener, x.host, x.oldSigner)
	x.git.Write(t, "file.txt", []byte("after upgrade\n"))
	want := x.git.CommitFile(t, "after upgrade")
	x.git.Git(t, x.git.Work, "push", x.git.Bare, "main")
	x.git.Git(t, x.app.directory, "fetch", "oberth", "main")
	if got := x.git.Git(t, x.app.directory, "rev-parse", "FETCH_HEAD"); got != want {
		t.Fatal("existing binding did not fetch the new commit", got, want)
	}
	after, err := os.ReadFile(filepath.Join(x.app.directory, ".git", "config"))
	if err != nil || !bytes.Equal(x.before, after) {
		t.Fatal("upgrade rewrote checkout bindings", err)
	}
}

type adminGitFixture struct {
	install   signedMaintenance
	git       *gittest.Fixture
	app       application
	before    []byte
	oldSigner ssh.Signer
	listener  net.Listener
	host      ssh.PublicKey
}

func newAdminGitFixture(t *testing.T) adminGitFixture {
	t.Helper()
	x := adminGitFixture{install: signedMaintenanceFixture(t), git: gittest.New(t)}
	var err error
	x.listener, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = x.listener.Close() })
	_, port, _ := net.SplitHostPort(x.listener.Addr().String())
	x.install.session.choices.URL = "https://127.0.0.1"
	x.install.session.choices.SSHPort, err = strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	rerunSignedInstall(t, x.install, "v0.30.24", x.install.previous)
	x.app, _, _ = x.install.rollbackApplication(t)
	x.install.wireGitHelper(&x.app, composeBinary(t))
	x.app.directory = t.TempDir()
	x.git.Git(t, x.app.directory, "init", "--initial-branch=main")
	old := installedProfile(t, x.app)
	session := flowSession{app: x.app, ctx: t.Context(), resolved: client.Options{URL: old.ServerURL, ClientKey: old.AdminKey}}
	if err = session.bindCheckout(gittest.Repository, old.KnownHosts); err != nil {
		t.Fatal(err)
	}
	x.before, err = os.ReadFile(filepath.Join(x.app.directory, ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(old.AdminKey)
	if err != nil {
		t.Fatal(err)
	}
	x.oldSigner, err = ssh.ParsePrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	x.host = serveRotatingAdminGit(t, &x.install, x.git, x.listener)
	return x
}

func assertAdminGitKeyRefused(t *testing.T, listener net.Listener, host ssh.PublicKey, old ssh.Signer) {
	t.Helper()
	conn, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{User: "git", Auth: []ssh.AuthMethod{ssh.PublicKeys(old)}, HostKeyCallback: ssh.FixedHostKey(host), Timeout: 30 * time.Second})
	if conn != nil {
		_ = conn.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "unable to authenticate") {
		t.Fatal("copied old administrator key was not refused", err)
	}
}

func serveRotatingAdminGit(t *testing.T, f *signedMaintenance, git *gittest.Fixture, listener net.Listener) ssh.PublicKey {
	t.Helper()
	now := time.Now //nolint:forbidigo // Real SSH sockets require wall-clock deadlines.
	db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "state.db"), store.DefaultOptions(now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f.session.engine.CheckEndpoint = func(ctx context.Context, p installer.Profile) error {
		secret, err := f.session.engine.Cluster.Client.CoreV1().Secrets(p.Namespace).Get(ctx, "oberth-admin", meta.GetOptions{})
		if err != nil {
			return err
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey(secret.Data["push.pub"])
		if err != nil {
			return err
		}
		cert := rotationCertificate(t, p)
		return db.InstallAdmin(ctx, stateport.Action{Actor: "installation"}, stateport.IdentityRegistration{Key: stateport.Key{Identity: "install-admin", Fingerprint: ssh.FingerprintSHA256(key), Kind: "installer", Admin: true}, SPKI: base64.StdEncoding.EncodeToString(cert.RawSubjectPublicKeyInfo)})
	}
	p := installedProfile(t, f.session.app)
	if err = f.session.engine.CheckEndpoint(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	secret, err := f.session.engine.Cluster.Client.CoreV1().Secrets(p.Namespace).Get(t.Context(), "oberth-ssh-host", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	host, err := ssh.ParsePrivateKey(secret.Data["key"])
	if err != nil {
		t.Fatal(err)
	}
	owner := &serverOwners{c: &composition{store: db, clock: serverClock{Now: now}}}
	server, err := sshserver.New(sshserver.Config{Signer: host, Lookup: owner.sshIdentity, Now: now, BookLease: owner.bookGitLease, Run: func(ctx context.Context, session sshserver.Session) error {
		if session.Command.Service != "git-upload-pack" || session.Command.Repository != gittest.Repository || session.Identity.Actor != "install-admin" {
			return errors.New("unexpected administrator Git session")
		}
		cmd := exec.CommandContext(ctx, git.Binary, "upload-pack", git.Bare)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = session.Input, session.Output, session.Diagnostics
		cmd.WaitDelay = time.Second
		return cmd.Run()
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, listener) }()
	t.Cleanup(func() { cancel(); <-done })
	return host.PublicKey()
}
