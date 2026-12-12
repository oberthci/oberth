package gitcache_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestReceiveResumeWithAllPushOptions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options []string
		refusal string
	}{
		{name: "resume assist file", options: []string{"oberth.resume=1", "oberth.assist=0", "oberth.file=.oberth/build.yaml"}},
		{name: "existing run assist file plus resume", options: []string{"oberth.run=1", "oberth.assist=0", "oberth.file=.oberth/build.yaml", "oberth.resume=1"}},
		{name: "six options", options: []string{"oberth.run=1", "oberth.assist=0", "oberth.file=.oberth/build.yaml", "oberth.resume=1", "oberth.agent=lane", "oberth.host=local"}},
		{name: "seven options", options: []string{"oberth.run=1", "oberth.assist=0", "oberth.file=.oberth/build.yaml", "oberth.resume=1", "oberth.agent=lane", "oberth.host=local", "oberth.resume=1"}, refusal: "push has more than six options"},
		{name: "duplicate", options: []string{"oberth.resume=1", "oberth.assist=0", "oberth.file=.oberth/build.yaml", "oberth.resume=1"}, refusal: "pre-receive hook declined"},
		{name: "contradictory", options: []string{"oberth.run=0", "oberth.assist=0", "oberth.file=.oberth/build.yaml", "oberth.resume=1"}, refusal: "pre-receive hook declined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := gittest.New(t)
			gates, deliveries := 0, 0
			c := receiveCache(t, f, func(_ context.Context, e gitcache.ReceiveEvent, _ *gitcache.ReceiveSource) error {
				gates++
				checkResumeReceiveOptions(t, e)
				checkResumeReceiveSession(t, e, tc.name == "six options")
				return nil
			})
			r := gateReceive(f)
			var wire, diagnostics bytes.Buffer
			r.Output, r.Diagnostics = &wire, &diagnostics
			r.Input = receiveBatchInput(t, f, []gitcache.RefUpdate{{Ref: "refs/heads/fix", NewSHA: f.Commit}}, tc.options)
			r.Deliver = func(_ context.Context, e gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
				deliveries++
				checkResumeReceiveOptions(t, e)
				checkResumeReceiveSession(t, e, tc.name == "six options")
				return gitcache.ReceiveFeedback{}, nil
			}
			err := c.Receive(t.Context(), r)
			if tc.refusal != "" {
				if err == nil || gates != 0 || deliveries != 0 || !strings.Contains(diagnostics.String()+wire.String(), tc.refusal) {
					t.Fatalf("invalid options reached admission: err=%v gates=%d deliveries=%d diagnostics=%q wire=%q", err, gates, deliveries, diagnostics.String(), wire.String())
				}
				return
			}
			if err != nil || gates != 1 || deliveries != 1 {
				t.Fatalf("supported options refused: err=%v gates=%d deliveries=%d diagnostics=%q wire=%q", err, gates, deliveries, diagnostics.String(), wire.String())
			}
		})
	}
}

func checkResumeReceiveOptions(t *testing.T, e gitcache.ReceiveEvent) {
	t.Helper()
	if !e.Options.Run || !e.Options.Resume || e.Options.Assist == nil || *e.Options.Assist || e.Options.File != ".oberth/build.yaml" {
		t.Errorf("receive lost options: %+v", e.Options)
	}
}

func checkResumeReceiveSession(t *testing.T, e gitcache.ReceiveEvent, want bool) {
	t.Helper()
	if want && (e.Options.Agent != "lane" || e.Options.Host != "local") {
		t.Errorf("session metadata lost: %+v", e.Options)
	}
}
