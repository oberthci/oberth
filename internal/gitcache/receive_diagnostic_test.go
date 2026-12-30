package gitcache_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestReceiveFailureOverSSH(t *testing.T) {
	for _, tc := range []struct{ name, script, reason string }{
		{"exit", "exit 128", "Git receive exited with code 128."},
		{"signal", "kill -KILL $$", "Git receive stopped by a signal."},
		{"partial", "printf 0008x", "Git receive reply incomplete."},
		{"limit", "echo 'pack exceeds maximum allowed size' >&2; exit 1", "pack exceeds "},
		{"accepted", "printf 0008x", "Git receive reply incomplete."},
	} {
		t.Run(tc.name, func(t *testing.T) { checkReceiveFailure(t, tc.name, tc.script, tc.reason) })
	}
}

func checkReceiveFailure(t *testing.T, name, script, reason string) {
	t.Helper()
	f := gittest.New(t)
	c, log := receiveFailureCache(t, f, name, script)
	ref := "refs/heads/topic"
	r := openPushRequest(t, f, []gitcache.RefUpdate{{Ref: ref, NewSHA: f.Commit}})
	var feedback, protocol bytes.Buffer
	r.Diagnostics, r.Output, r.AlwaysRun = &feedback, &protocol, true
	var delivered string
	r.Deliver = func(_ context.Context, e gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
		delivered = e.ID
		return gitcache.ReceiveFeedback{}, nil
	}
	_ = receiveOpenPushOverSSH(t, c, r)
	out := feedback.String()
	if strings.Contains(out+protocol.String(), "private") || strings.Contains(out, "Git operation could not finish") || strings.Count(out, reason) != 1 {
		t.Fatal("missing, duplicate or unsafe diagnostic", out)
	}
	if name == "limit" {
		if log.observation != "" || strings.Contains(out, "receive-") {
			t.Fatal("overrode pack refusal", out)
		}
		return
	}
	id := log.check(t, out, reason)
	if name == "accepted" {
		if delivered != id || !strings.Contains(out, "accepted") {
			t.Fatal("lost accepted push", delivered, out)
		}
		if f.Git(t, f.Store(), "rev-parse", ref) != f.Commit {
			t.Fatal("lost accepted ref")
		}
	}
}

func receiveFailureCache(t *testing.T, f *gittest.Fixture, name, script string) (*gitcache.Cache, *receiveFailureLog) {
	t.Helper()
	cfg := reviewConfig(t, f)
	cfg.PreReceive = func(context.Context, gitcache.ReceiveEvent, *gitcache.ReceiveSource) error { return nil }
	binary := shellQuote(f.Binary) + " \"$@\""
	prefix := "printf '0000000c\\003private'; dd bs=1 count=4 >/dev/null 2>&1"
	if name == "accepted" {
		prefix = binary + " || exit $?"
	}
	body := "#!/bin/sh\ncase \" $* \" in *' receive-pack '*) " + prefix + "; echo 'fatal: /private/token' >&2; " + script + ";; *) exec " + binary + ";; esac\n"
	cfg.Binary = filepath.Join(f.Root, "receive-failure")
	if err := testwait.WriteExecutable(cfg.Binary, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	var log receiveFailureLog
	cfg.Log = log.record
	return thirdInit(t, cfg), &log
}

type receiveFailureLog struct{ native, observation string }

func (l *receiveFailureLog) record(what, detail string) {
	switch what {
	case "receive-pack":
		l.native = detail
	case "Git receive failed":
		l.observation = detail
	}
}

func (l *receiveFailureLog) check(t *testing.T, out, reason string) string {
	t.Helper()
	_, id, ok := strings.Cut(strings.TrimSpace(out), "Give the operator receive-")
	raw, err := hex.DecodeString(id)
	if !ok || err != nil || len(raw) != 16 || !strings.Contains(out, "before retrying") {
		t.Fatal("missing receive ID or retry advice", out)
	}
	if !strings.HasPrefix(l.native, "receive-"+id+" ") || !strings.Contains(l.native, "fatal: /private/token") || l.observation != "receive-"+id+" "+reason {
		t.Fatal("uncorrelated failure", out, l)
	}
	return id
}
