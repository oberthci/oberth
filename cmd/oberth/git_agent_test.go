package main

import (
	"bytes"
	"errors"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/gitssh"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestGitHelperAddsAgentPushOption(t *testing.T) {
	for _, mode := range []string{"no-options", "options", "explicit", "explicit-host", "all-options", "noop", "malformed", "too-many"} {
		t.Run(mode, func(t *testing.T) {
			input := helperAgentFixture(mode)
			reader := &agentPushInput{ReadCloser: io.NopCloser(bytes.NewReader(input.Bytes())), agent: "lane", host: "local"}
			out, err := io.ReadAll(reader)
			if mode == "malformed" || mode == "too-many" {
				if err == nil {
					t.Fatal("malformed prefix accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertAgentPackets(t, mode, out)
		})
	}
}

func helperAgentFixture(mode string) *bytes.Buffer {
	if mode == "noop" {
		return bytes.NewBufferString("0000")
	}
	if mode == "malformed" {
		return bytes.NewBufferString("ffff")
	}
	var input bytes.Buffer
	capabilities := "report-status"
	if mode != "no-options" {
		capabilities += " push-options"
	}
	writeAgentPacket(&input, []byte(strings.Repeat("a", 40)+" "+strings.Repeat("b", 40)+" refs/heads/fix/1-work\x00"+capabilities+"\n"))
	input.WriteString("0000")
	for _, option := range helperAgentOptions(mode) {
		writeAgentPacket(&input, []byte(option))
	}
	if mode != "no-options" {
		input.WriteString("0000")
	}
	input.WriteString("PACK\x00\x01\xffpayload")
	return &input
}
func helperAgentOptions(mode string) []string {
	switch mode {
	case "options":
		return []string{"oberth.assist=0"}
	case "explicit":
		return []string{"oberth.agent=explicit"}
	case "explicit-host":
		return []string{"oberth.host=chosen"}
	case "all-options":
		return []string{"oberth.agent=explicit", "oberth.host=chosen", "oberth.run=1", "oberth.assist=0", "oberth.resume=1", "oberth.file=.oberth/build.yaml"}
	case "too-many":
		return strings.Split(strings.Repeat("oberth.run=1 ", 6)+"oberth.run=1", " ")
	default:
		return nil
	}
}
func assertAgentPackets(t *testing.T, mode string, out []byte) {
	if mode == "noop" {
		if string(out) != "0000" {
			t.Fatal(string(out))
		}
		return
	}
	want := "oberth.agent=lane"
	if mode == "explicit" || mode == "all-options" {
		want = "oberth.agent=explicit"
	}
	if bytes.Count(out, []byte("oberth.agent=")) != 1 || !bytes.Contains(out, []byte(want)) || !bytes.Contains(out, []byte("push-options")) || !bytes.HasSuffix(out, []byte("PACK\x00\x01\xffpayload")) {
		t.Fatalf("helper changed commands/options/pack: %q", out)
	}
	assertAgentHost(t, mode, out)
	if mode == "options" && !bytes.Contains(out, []byte("oberth.assist=0")) {
		t.Fatal("explicit opt-out lost")
	}
}

func assertAgentHost(t *testing.T, mode string, out []byte) {
	t.Helper()
	host := "oberth.host=local"
	if mode == "explicit-host" || mode == "all-options" {
		host = "oberth.host=chosen"
	}
	if bytes.Count(out, []byte("oberth.host=")) != 1 || !bytes.Contains(out, []byte(host)) {
		t.Fatalf("helper lost or replaced session host: %q", out)
	}
}

func TestGitHelperSessionKeepsNativeInputPollable(t *testing.T) {
	for _, agent := range []string{"", "lane"} {
		t.Run("agent="+agent, func(t *testing.T) {
			t.Setenv("OBERTH_AGENT", agent)
			var pipe [2]int
			if err := unix.Pipe(pipe[:]); err != nil {
				t.Fatal(err)
			}
			input := os.NewFile(uintptr(pipe[0]), "native-git-input")
			t.Cleanup(func() { _ = input.Close(); _ = unix.Close(pipe[1]) })
			cfg := gitssh.Config{Identity: "operator.key", Command: "git-receive-pack 'origin/team/repo.git'", Now: func() time.Time { return time.Unix(100, 0) }}
			checked := false
			cfg.ReadFile = func(_ string, _ bool) ([]byte, error) {
				checked = true
				flags, err := unix.FcntlInt(uintptr(pipe[0]), unix.F_GETFL, 0)
				if err != nil {
					t.Error(err)
				}
				if flags&unix.O_NONBLOCK == 0 {
					t.Error("session wrapper hid the native pipe from the runtime poller")
				}
				return nil, errors.New("stop after checking input")
			}
			a := application{in: input, out: io.Discard, diagnostic: io.Discard, config: client.Config{Now: cfg.Now}, env: func(name string) string {
				if name == "OBERTH_AGENT" {
					return agent
				}
				return ""
			}}
			if err := a.streamGitSSH(t.Context(), cfg); err == nil || !checked {
				t.Fatal("input adapter did not reach SSH input preparation", err, checked)
			}
		})
	}
}
