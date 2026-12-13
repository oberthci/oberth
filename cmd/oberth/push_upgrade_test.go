package main

import (
	"bytes"
	"context"
	"fmt"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sshserver"
	"github.com/oberthci/oberth/internal/stateport"
	"golang.org/x/crypto/ssh"
	"k8s.io/utils/clock"
)

func TestGitStartupRefusalIsNotAPushRefusal(t *testing.T) {
	_, authority, db := pushOnlyReceiveFixture(t, "agent", false)
	owner := authority.owner
	owner.c.health = &health{}
	key := observationSigner(t)
	server, err := sshserver.New(sshserver.Config{Signer: key, Now: clock.RealClock{}.Now, Lookup: func(context.Context, ssh.PublicKey) (sshserver.Identity, error) {
		return sshserver.Identity{Actor: "lane", Fingerprint: "absent", CanAccess: func(string) bool { return true }}, nil
	}, Run: owner.gitSession})
	if err != nil {
		t.Fatal(err)
	}
	for _, stopping := range []bool{false, true} {
		if stopping {
			owner.c.health.stop()
		}
		for _, verb := range []string{"git-upload-pack", "git-receive-pack"} {
			t.Run(fmt.Sprintf("%s/stopping=%t", verb, stopping), func(t *testing.T) {
				output, err := repositorySSHCommand(t, server, key, verb+" 'origin/team/widget.git'")
				if err == nil || !strings.Contains(output, "Server is not ready; Git did not start.") || !strings.Contains(output, "Wait for the server to be ready, then retry the Git command.") {
					t.Fatal("startup became a push refusal", err, output)
				}
			})
		}
	}
	audit, err := db.AdministrativeAudit(t.Context(), []string{"origin/team/widget"}, stateport.AdministrativeFilter{Action: "receive.refused", Limit: 20})
	if err != nil || len(audit) != 0 {
		t.Fatal("startup recorded a rejected push", audit, err)
	}
	owner.c.health = &health{started: true}
	err = owner.gitSession(t.Context(), sshserver.Session{Identity: sshserver.Identity{Fingerprint: "absent"}})
	if publicerr.Classify(err).Code() != publicerr.NotFound {
		t.Fatal("ready path lost authority check", err)
	}
}

func TestClientGitSSHWaitIsScopedAwayFromForge(t *testing.T) {
	dir := t.TempDir()
	identity, _ := composeSSHKey(t, dir, "identity")
	_, host := composeSSHKey(t, dir, "host")
	pins := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(pins, []byte(knownhosts.Line([]string{"[example.invalid]:2222"}, host)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := gitssh.Config{Identity: identity, KnownHosts: pins, Scratch: dir}
	for _, forge := range []bool{false, true} {
		t.Run(fmt.Sprint(forge), func(t *testing.T) { synctest.Test(t, func(t *testing.T) { checkClientGitSSHScope(t, cfg, forge) }) })
	}
}

func checkClientGitSSHScope(t *testing.T, cfg gitssh.Config, forge bool) {
	t.Helper()
	start := (clock.RealClock{}).Now()
	calls := 0
	cfg = gitssh.Config{Host: "example.invalid", Port: "2222", User: "git", Command: "git-upload-pack 'r.git'", Identity: cfg.Identity, KnownHosts: cfg.KnownHosts, Scratch: cfg.Scratch, Now: clock.RealClock{}.Now, Dial: func(context.Context, string) (net.Conn, error) {
		calls++
		return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	}}
	var output, diagnostic bytes.Buffer
	a := application{in: strings.NewReader(""), out: &output, diagnostic: &diagnostic, config: client.Config{Now: cfg.Now}, env: func(name string) string {
		if forge && name == gitssh.ConfigEnvironment {
			return "server-side"
		}
		return ""
	}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	err := a.streamGitSSH(ctx, cfg)
	elapsed := (clock.RealClock{}).Now().Sub(start)
	if err == nil || output.Len() != 0 {
		t.Fatal("unexpected result", err, output.String())
	}
	want, low, high := time.Second, 2, 10
	if forge {
		want, low, high = 0, 1, 1
	}
	if elapsed != want {
		t.Fatal("wrong client/forge wait duration", forge, elapsed)
	}
	if calls < low || calls > high {
		t.Fatal("wrong client/forge dial count", forge, calls)
	}
}

func TestUnknownPushRemedyReadsCurrentRefsWithNativeGit(t *testing.T) {
	f := gittest.New(t)
	f.Git(t, f.Work, "remote", "add", "oberth", f.Bare)
	f.Git(t, f.Bare, "update-ref", "refs/heads/fix/1-topic", f.Commit)
	command, _, ok := strings.Cut(strings.TrimPrefix(gitssh.PushUnknownRemedy, "Run "), ";")
	args := strings.Fields(command)
	if !ok || len(args) != 3 || args[0] != "git" {
		t.Fatal("remedy has no complete Git command", command)
	}
	output := f.Git(t, f.Work, args[1:]...)
	if !strings.Contains(output, f.Commit+"\trefs/heads/fix/1-topic") {
		t.Fatal("remedy did not show the current pushed ref", output)
	}
}
