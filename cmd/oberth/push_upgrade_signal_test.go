package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh/knownhosts"
)

func TestGitSSHInterruptEndsRefusalWait(t *testing.T) {
	binary := composeBinary(t)
	config := upgradeSSHConfig(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "git-ssh", "--config", config, "git@127.0.0.1", "git-receive-pack 'origin/team/widget.git'")
	cmd.Env = append(os.Environ(), "OBERTH_GIT_SSH_CONFIG=", "OBERTH_AGENT=")
	var output bytes.Buffer
	cmd.Stdout = &output
	diagnostic, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	reader := bufio.NewReader(diagnostic)
	line, err := reader.ReadString('\n')
	if err != nil || line != "Server is not answering; trying again for up to 75 s.\n" {
		t.Fatal("missing connected wait notice", line, err)
	}
	// The notice is the readiness handshake; no wall-clock race starts the signal.
	cancelBound, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	kill := context.AfterFunc(cancelBound, func() { _ = cmd.Process.Kill() })
	defer kill()
	if err = cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	tail, readErr := io.ReadAll(reader)
	err = cmd.Wait()
	if readErr != nil || output.Len() != 0 {
		t.Fatal("unexpected process output", readErr, output.String())
	}
	assertUpgradeInterrupt(t, err, string(tail), cancelBound.Err())
}

func upgradeSSHConfig(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	_ = listener.Close()
	dir := t.TempDir()
	identity, _ := composeSSHKey(t, dir, "identity")
	_, host := composeSSHKey(t, dir, "host")
	pins := filepath.Join(dir, "known_hosts")
	config := filepath.Join(dir, "ssh.config")
	if err = os.WriteFile(pins, []byte(knownhosts.Line([]string{"[127.0.0.1]:" + port}, host)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(config, sshConfiguration(sshConnection{Host: "127.0.0.1", User: "git", Port: port, Key: identity, Hosts: pins}), 0600); err != nil {
		t.Fatal(err)
	}
	return config
}

func assertUpgradeInterrupt(t *testing.T, err error, diagnostic string, timeout error) {
	t.Helper()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 130 || timeout != nil || strings.Contains(diagnostic, "Fix the reported local SSH") {
		t.Fatal("interrupt lost pre-send cancellation", err, diagnostic, timeout)
	}
}
