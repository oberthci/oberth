package sshserver

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/sshserver/sshtest"
	"golang.org/x/crypto/ssh"
)

func TestGitPackRequiresLiveChannelLease(t *testing.T) {
	for _, shape := range []string{"old-fetch", "old-push", "expired-fetch", "booked-push"} {
		t.Run(shape, func(t *testing.T) { checkGitChannelLease(t, shape) })
	}
}

func checkGitChannelLease(t *testing.T, shape string) {
	host, key := signer(t), signer(t)
	var booked, admitted, ended, ran int
	s, err := New(Config{Signer: host, Now: func() time.Time { return time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC) },
		Lookup: func(context.Context, ssh.PublicKey) (Identity, error) {
			return Identity{Actor: "person", Fingerprint: "registered", CanAccess: func(string) bool { return true }}, nil
		},
		BookLease: func(_ context.Context, identity Identity, request gitport.AgentLeaseRequest) (AgentLease, error) {
			if identity.Fingerprint == "registered" && request.Agent == "fixture" {
				booked++
			}
			return AgentLease{End: func() { ended++ }, Admit: func(ctx context.Context, _ Command) (context.Context, error) {
				admitted++
				if shape == "expired-fetch" {
					return ctx, leaseRequired{}
				}
				return ctx, nil
			}}, nil
		}, Run: func(context.Context, Session) error { ran++; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	left, right := sshtest.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.Handle(t.Context(), right) }()
	native, channels, requests, err := ssh.NewClientConn(left, "local:22", &ssh.ClientConfig{User: "git", Auth: []ssh.AuthMethod{ssh.PublicKeys(key)}, HostKeyCallback: ssh.FixedHostKey(host.PublicKey())})
	if err != nil {
		_ = left.Close()
		t.Fatal(err)
	}
	client := ssh.NewClient(native, channels, requests)
	defer client.Close()
	modern := shape == "booked-push" || shape == "expired-fetch"
	output, reply := probeGitPack(t, client, shape, modern)
	_ = client.Close()
	<-done
	if reply == nil || reply.Type != "exit-status" || booked != admitted || admitted != ended || (booked == 1) != modern {
		t.Fatalf("SSH result %v, lease lifecycle %v/%v/%v", reply, booked, admitted, ended)
	}
	assertPackOutcome(t, shape, output, ran)
}

func probeGitPack(t *testing.T, client *ssh.Client, shape string, modern bool) (string, *ssh.Request) {
	t.Helper()
	kind, data := "session", []byte(nil)
	if modern {
		kind, data = gitport.AgentLeaseChannel, ssh.Marshal(gitport.AgentLeaseRequest{Agent: "fixture"})
	}
	ch, replies, err := client.OpenChannel(kind, data)
	if err != nil {
		t.Fatal(err)
	}
	command := "git-upload-pack"
	if shape == "old-push" || shape == "booked-push" {
		command = "git-receive-pack"
	}
	if ok, err := ch.SendRequest("exec", true, ssh.Marshal(struct{ Command string }{command + " '/origin/team/widget.git'"})); !ok || err != nil {
		t.Fatalf("exec: %v, %v", ok, err)
	}
	var output bytes.Buffer
	if _, err = output.ReadFrom(ch.Stderr()); err != nil {
		t.Fatal(err)
	}
	return output.String(), <-replies
}

func assertPackOutcome(t *testing.T, shape, output string, ran int) {
	t.Helper()
	if shape == "booked-push" {
		if ran != 1 || output != "" {
			t.Fatalf("pack run = %d, stderr %q", ran, output)
		}
	} else if ran != 0 || output != gitport.AgentLeaseRequired+"\n" {
		t.Fatalf("refusal ran pack %d times, stderr %q", ran, output)
	}
}
