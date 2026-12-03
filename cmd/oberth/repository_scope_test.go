package main

import (
	"context"
	"io"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/sshserver"
	"github.com/oberthci/oberth/internal/sshserver/sshtest"
	"golang.org/x/crypto/ssh"
	"k8s.io/utils/clock"
)

func TestRepositoryScopeSSHRefusesPushAndFetchBeforeGit(t *testing.T) {
	for _, admin := range []bool{false, true} {
		for _, verb := range []string{"git-upload-pack", "git-receive-pack"} {
			checkRepositoryScopeSSH(t, admin, verb)
		}
	}
}

func checkRepositoryScopeSSH(t *testing.T, admin bool, verb string) {
	t.Helper()
	who := actor.Actor{Identity: "sandbox", AuthMethod: "ssh", Admin: admin, Scope: []string{"origin/team/sandbox"}}
	var called, refused atomic.Int64
	key := observationSigner(t)
	server, err := sshserver.New(sshserver.Config{Signer: key, Now: clock.RealClock{}.Now, Lookup: func(context.Context, ssh.PublicKey) (sshserver.Identity, error) {
		return sshserver.Identity{Actor: who.Identity, CanAccess: who.CanTouchRepository}, nil
	}, Refused: func(context.Context, sshserver.Session, error) error { refused.Add(1); return nil }, Run: func(_ context.Context, s sshserver.Session) error {
		called.Add(1)
		_, err := io.WriteString(s.Output, "git reached")
		return err
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"origin/team/product", "origin/team/sandbox-more", "origin/other/sandbox", "origin/team/sandbox"} {
		before, denied := called.Load(), refused.Load()
		output, err := repositorySSHCommand(t, server, key, verb+" '/"+repo+".git'")
		if repo == "origin/team/sandbox" {
			if err != nil || called.Load() != before+1 || output != "git reached" {
				t.Fatal("own repository refused", err, output)
			}
		} else if err == nil || called.Load() != before || refused.Load() != denied+1 {
			t.Fatal("outside repository reached Git", admin, verb, repo, err, output)
		}
	}
}

func repositorySSHCommand(t *testing.T, server *sshserver.Server, key ssh.Signer, command string) (string, error) {
	t.Helper()
	left, right := sshtest.Pipe()
	done := make(chan error, 1)
	go func() { done <- server.Handle(t.Context(), right) }()
	conn, channels, requests, err := ssh.NewClientConn(left, "local:22", &ssh.ClientConfig{User: "git", Auth: []ssh.AuthMethod{ssh.PublicKeys(key)}, HostKeyCallback: ssh.FixedHostKey(key.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	client := ssh.NewClient(conn, channels, requests)
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	output, err := session.CombinedOutput(command)
	_ = session.Close()
	_ = client.Close()
	<-done
	return string(output), err
}
