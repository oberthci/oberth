package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestGitHelperAddsAgentPushOption(t *testing.T) {
	for _, mode := range []string{"no-options", "options", "explicit", "noop", "malformed", "too-many"} {
		t.Run(mode, func(t *testing.T) {
			input := helperAgentFixture(mode)
			reader := &agentPushInput{ReadCloser: io.NopCloser(bytes.NewReader(input.Bytes())), agent: "lane"}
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
	var input bytes.Buffer
	capabilities := "report-status"
	if mode == "options" || mode == "explicit" || mode == "too-many" {
		capabilities += " push-options"
	}
	if mode == "noop" {
		input.WriteString("0000")
	} else {
		writeAgentPacket(&input, []byte(strings.Repeat("a", 40)+" "+strings.Repeat("b", 40)+" refs/heads/fix/1-work\x00"+capabilities+"\n"))
		input.WriteString("0000")
		if mode == "options" {
			writeAgentPacket(&input, []byte("oberth.assist=0"))
		}
		if mode == "explicit" {
			writeAgentPacket(&input, []byte("oberth.agent=explicit"))
		}
		if mode == "too-many" {
			for range 6 {
				writeAgentPacket(&input, []byte("oberth.run=1"))
			}
		}
		if strings.Contains(capabilities, "push-options") {
			input.WriteString("0000")
		}
		input.WriteString("PACK\x00\x01\xffpayload")
	}
	if mode == "malformed" {
		input.Reset()
		input.WriteString("ffff")
	}
	return &input
}
func assertAgentPackets(t *testing.T, mode string, out []byte) {
	if mode == "noop" {
		if string(out) != "0000" {
			t.Fatal(string(out))
		}
		return
	}
	want := "oberth.agent=lane"
	if mode == "explicit" {
		want = "oberth.agent=explicit"
	}
	if bytes.Count(out, []byte("oberth.agent=")) != 1 || !bytes.Contains(out, []byte(want)) || !bytes.Contains(out, []byte("push-options")) || !bytes.HasSuffix(out, []byte("PACK\x00\x01\xffpayload")) {
		t.Fatalf("helper changed commands/options/pack: %q", out)
	}
	if mode == "options" && !bytes.Contains(out, []byte("oberth.assist=0")) {
		t.Fatal("explicit opt-out lost")
	}
}
