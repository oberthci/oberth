package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestGitHelperPushOptionThroughNativeReceive(t *testing.T) {
	f := gittest.New(t)
	record := filepath.Join(f.Root, "push-option")
	hook := filepath.Join(f.Bare, "hooks", "pre-receive")
	script := "#!/bin/sh\ncat >/dev/null\nprintf '%s' \"$GIT_PUSH_OPTION_0:$GIT_PUSH_OPTION_1\" > " + shellArgument(record) + "\n"
	if err := testwait.WriteExecutable(hook, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	input := nativeAgentPush(t, f)
	command := exec.CommandContext(t.Context(), f.Binary, "-c", "receive.advertisePushOptions=true", "receive-pack", "--stateless-rpc", f.Bare)
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	command.Stdin = &agentPushInput{ReadCloser: io.NopCloser(bytes.NewReader(input)), agent: "lane", host: "local"}
	out, err := command.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("ok refs/heads/fix/1-work")) {
		t.Fatalf("native receive rejected helper packets: %s: %v", out, err)
	}
	option, err := os.ReadFile(record)
	if err != nil || string(option) != "oberth.agent=lane:oberth.host=local" {
		t.Fatal("native hook did not receive agent option", string(option), err)
	}
	if got := f.Git(t, f.Work, "--git-dir="+f.Bare, "rev-parse", "refs/heads/fix/1-work"); got != f.Commit {
		t.Fatal("helper changed pushed commit", got)
	}
}

func nativeAgentPush(t *testing.T, f *gittest.Fixture) []byte {
	t.Helper()
	var input bytes.Buffer
	writeAgentPacket(&input, []byte(strings.Repeat("0", 40)+" "+f.Commit+" refs/heads/fix/1-work\x00report-status\n"))
	input.WriteString("0000")
	command := exec.CommandContext(t.Context(), f.Binary, "pack-objects", "--stdout", "--revs")
	command.Dir = f.Work
	command.Stdin = strings.NewReader(f.Commit + "\n")
	pack, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	input.Write(pack)
	return input.Bytes()
}
