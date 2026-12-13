package gitssh

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestUpgradeUnsentAndUnknownPushMessages(t *testing.T) {
	for _, verb := range []string{"push", "parked push", "fetch"} {
		for _, stage := range []string{"refused", "accept-close", "mid-transfer"} {
			t.Run(verb+"/"+stage, func(t *testing.T) { checkUpgradeMessage(t, verb, stage) })
		}
	}
}

func checkUpgradeMessage(t *testing.T, verb, stage string) {
	t.Helper()
	host := newSigner(t)
	command := "git-receive-pack 'origin/team/widget.git'"
	if verb == "fetch" {
		command = "git-upload-pack 'origin/team/widget.git'"
	}
	cfg := shimConfig(t, host.PublicKey(), command)
	calls := 0
	cfg.Dial = func(context.Context, string) (net.Conn, error) {
		calls++
		switch stage {
		case "refused":
			return nil, errors.New("dial failed")
		case "accept-close":
			return loopback(t, func(c net.Conn) { _ = c.Close() })
		default:
			return loopback(t, serveThenDrop(host, true))
		}
	}
	err := PushDiagnostic(Run(t.Context(), cfg, IO{Input: io.NopCloser(strings.NewReader("")), Output: io.Discard, Diagnostics: io.Discard}))
	p := publicerr.Classify(err)
	want := upgradeAdvice(t, p, verb, stage)
	if p.Reason() != want {
		t.Fatalf("reason %q, want %q", p.Reason(), want)
	}
	if len(p.Reason()) > 80 || len(p.Remedy()) > 80 || calls != 1 {
		t.Fatal("unbounded diagnostic or replay", err, calls)
	}
}

func upgradeAdvice(t *testing.T, p *publicerr.Error, verb, stage string) string {
	t.Helper()
	want := map[string]string{"refused": "Server is not answering.", "accept-close": ReasonEnded, "mid-transfer": ReasonLost}[stage]
	if stage == "mid-transfer" && verb != "fetch" {
		want = "Push result is unknown; the connection ended before its reply."
		if p.Remedy() != "Run git ls-remote oberth; compare the pushed refs before pushing again." {
			t.Fatal("missing verification command", p.Remedy())
		}
	}
	if stage == "refused" {
		action := "Push"
		if verb == "fetch" {
			action = "Fetch"
		}
		if p.Remedy() != action+" again in a moment; the server may be restarting." {
			t.Fatal("lost restart remedy", p.Remedy())
		}
	}
	return want
}
