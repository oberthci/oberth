package gitcache_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/sshserver"
	"github.com/oberthci/oberth/internal/sshserver/sshtest"
	"golang.org/x/crypto/ssh"
	"k8s.io/utils/clock"
)

func receiveOpenPushOverSSH(t *testing.T, c *gitcache.Cache, request gitcache.ReceiveRequest) error {
	t.Helper()
	copies := inputForwarders(t)
	host, key := openPushSigner(t), openPushSigner(t)
	server, err := sshserver.New(sshserver.Config{
		Signer: host, Now: clock.RealClock{}.Now,
		Lookup: func(context.Context, ssh.PublicKey) (sshserver.Identity, error) {
			return sshserver.Identity{Actor: request.Actor, Fingerprint: request.Fingerprint,
				CanAccess: func(repo string) bool { return repo == request.Repository }}, nil
		},
		Run: func(ctx context.Context, session sshserver.Session) error {
			r := request
			r.Input, r.Output, r.Diagnostics = session.Input, session.Output, session.Diagnostics
			r.Begin, r.End = session.Begin, session.End
			return c.Receive(ctx, r)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	left, right := sshtest.Pipe()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Handle(ctx, right) }()
	t.Cleanup(func() { _ = left.Close(); _ = right.Close(); <-done })
	native, channels, requests, err := ssh.NewClientConn(left, "local:22", &ssh.ClientConfig{
		User: "git", Auth: []ssh.AuthMethod{ssh.PublicKeys(key)}, HostKeyCallback: ssh.FixedHostKey(host.PublicKey()),
	})
	if err != nil {
		t.Fatal(err)
	}
	client := ssh.NewClient(native, channels, requests)
	defer func() { _ = client.Close() }()
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	session.Stdout, session.Stderr = request.Output, request.Diagnostics
	input, err := session.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = session.Start("git-receive-pack '/" + request.Repository + ".git'"); err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(input, request.Input.(*openPushInput).data); err != nil {
		t.Fatal(err)
	}
	// Do not send EOF: the peer is waiting for the server's report.
	err = session.Wait()
	if ctx.Err() != nil {
		t.Fatal("SSH refusal waited for client EOF", err)
	}
	var status *ssh.ExitError
	if !errors.As(err, &status) || status.ExitStatus() != 1 {
		t.Fatal("refusal lost its SSH exit status", err)
	}
	requireInputForwarders(t, copies)
	return err
}

func openPushSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}
