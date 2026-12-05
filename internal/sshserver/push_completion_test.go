package sshserver

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/publicerr"
	"golang.org/x/crypto/ssh"
	"k8s.io/utils/clock"
)

func TestPushCompletionLines(t *testing.T) {
	for _, name := range []string{"normal", "slow", "multi", "no run", "empty receipt", "partial receipt", "unchanged"} {
		t.Run(name, func(t *testing.T) { checkPushCompletionLines(t, name) })
	}
}

func checkPushCompletionLines(t *testing.T, name string) {
	t.Helper()
	e := newReviewEnv(t)
	refs, want := pushCompletionLines(name)
	address, host := servePushCompletion(t, e, name, want)
	shim, config := pushSSHClient(t, address, host)
	args := []string{"push"}
	if name != "no run" {
		args = append(args, "-o", "oberth.run=1")
	}
	args = append(args, "git@127.0.0.1:"+gittest.Repository+".git")
	for _, ref := range refs {
		args = append(args, "HEAD:"+ref)
	}
	cmd := exec.Command(e.f.Binary, args...)
	cmd.Dir = e.f.Work
	cmd.Env = append(os.Environ(), "GIT_SSH="+shim, "GIT_SSH_VARIANT=simple", gitssh.ConfigEnvironment+"="+config, "GORACE=atexit_sleep_ms=0")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("push failed: %v\n%s", err, output)
	}
	for _, line := range want {
		if strings.Count(string(output), line+"\n") != 1 {
			t.Fatalf("missing complete result %q:\n%s", line, output)
		}
	}
}

func pushCompletionLines(name string) ([]string, []string) {
	if name == "unchanged" {
		return []string{"refs/heads/main"}, []string{"no refs changed; nothing ran."}
	}
	refs := []string{"refs/heads/feature"}
	if name == "multi" || name == "empty receipt" || name == "partial receipt" {
		refs = append(refs, "refs/heads/second")
	}
	var want []string
	for i, ref := range refs {
		line := fmt.Sprintf("%s r%d: run started.", ref, i+1)
		if name == "no run" {
			line = ref + ": branch parked; nothing ran."
		}
		if name == "empty receipt" || name == "partial receipt" && i > 0 {
			line = ref + ": run result is pending. " + publicerr.RunListCommand("origin/team/widget", ref)
		}
		want = append(want, line)
	}
	return refs, want
}

func servePushCompletion(t *testing.T, e *reviewEnv, name string, want []string) (string, ssh.Signer) {
	t.Helper()
	host := signer(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(Config{Signer: host, Now: clock.RealClock{}.Now,
		Lookup: func(context.Context, ssh.PublicKey) (Identity, error) {
			return Identity{Actor: "operator", Fingerprint: "key", CanAccess: func(string) bool { return true }}, nil
		}, Run: func(ctx context.Context, s Session) error {
			r := agent(e.f)
			r.Input, r.Output, r.Diagnostics, r.Begin, r.End = s.Input, s.Output, s.Diagnostics, s.Begin, s.End
			r.Deliver = func(_ context.Context, event gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
				if name == "unchanged" {
					t.Error("unchanged push created a receive")
				}
				if name == "slow" {
					<-time.After(200 * time.Millisecond)
				}
				if name == "empty receipt" {
					return gitcache.ReceiveFeedback{}, nil
				}
				if name == "partial receipt" {
					return gitcache.ReceiveFeedback{Lines: want[:1], Refs: []string{event.Updates[0].Ref}}, nil
				}
				refs := make([]string, 0, len(event.Updates))
				for _, update := range event.Updates {
					refs = append(refs, update.Ref)
				}
				return gitcache.ReceiveFeedback{Lines: want, Refs: refs}, nil
			}
			return e.c.Receive(ctx, r)
		}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, listener) }()
	t.Cleanup(func() { cancel(); <-done })
	return listener.Addr().String(), host
}

func pushSSHClient(t *testing.T, address string, host ssh.Signer) (string, string) {
	t.Helper()
	directory := t.TempDir()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	identity := filepath.Join(directory, "identity")
	if err = os.WriteFile(identity, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	hostname, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	pins := filepath.Join(directory, "known_hosts")
	if err = os.WriteFile(pins, append([]byte("["+hostname+"]:"+port+" "), ssh.MarshalAuthorizedKey(host.PublicKey())...), 0600); err != nil {
		t.Fatal(err)
	}
	configuration := filepath.Join(directory, "ssh-config")
	data := fmt.Sprintf("Host 127.0.0.1\n Port %s\n IdentitiesOnly yes\n BatchMode yes\n StrictHostKeyChecking yes\n GlobalKnownHostsFile /dev/null\n IdentityFile %s\n UserKnownHostsFile %s\n", port, identity, pins)
	if err = os.WriteFile(configuration, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(directory, "oberth-git-ssh")
	if err = os.Symlink(binary, shim); err != nil {
		t.Fatal(err)
	}
	return shim, configuration
}
