package gitssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"k8s.io/utils/clock"
)

func refusedDial() error { return &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED} }

func TestUpgradeRefusalBudgetNoticeAndCancellation(t *testing.T) {
	for _, limit := range []time.Duration{75 * time.Second, time.Second, 5 * time.Second, 500 * time.Millisecond} {
		t.Run(limit.String(), func(t *testing.T) {
			cfg := shimConfig(t, newSigner(t).PublicKey(), "git-receive-pack 'r.git'")
			cfg.WaitForServer = true
			synctest.Test(t, func(t *testing.T) { checkUpgradeWait(t, cfg, limit) })
		})
	}
}

func upgradeWaitContext(t *testing.T, limit time.Duration) context.Context {
	t.Helper()
	if limit == 75*time.Second {
		return t.Context()
	}
	if limit == 500*time.Millisecond {
		ctx, cancel := context.WithCancel(t.Context())
		timer := time.AfterFunc(limit, cancel)
		t.Cleanup(func() { timer.Stop(); cancel() })
		return ctx
	}
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	t.Cleanup(cancel)
	return ctx
}

func checkUpgradeWait(t *testing.T, cfg Config, limit time.Duration) {
	t.Helper()
	start := (clock.RealClock{}).Now()
	ctx := upgradeWaitContext(t, limit)
	calls := 0
	cfg.Dial = func(context.Context, string) (net.Conn, error) { calls++; return nil, refusedDial() }
	notice := &upgradeNotice{start: start}
	err := PushDiagnostic(Run(ctx, cfg, IO{Input: io.NopCloser(strings.NewReader("")), Output: io.Discard, Diagnostics: notice}))
	if elapsed := (clock.RealClock{}).Now().Sub(start); elapsed != limit {
		t.Fatalf("wait %s, want %s; %v", elapsed, limit, err)
	}
	if calls < 2 || calls > 45 {
		t.Fatal("wrong bounded retry count", calls)
	}
	if cause := ctx.Err(); cause != nil && !errors.Is(err, cause) {
		t.Fatal("lost caller cancellation/deadline", err)
	}
	checkUpgradeNotice(t, notice, limit, err)
}

type upgradeNotice struct {
	bytes.Buffer
	start time.Time
	at    time.Duration
}

func (n *upgradeNotice) Write(p []byte) (int, error) {
	n.at = (clock.RealClock{}).Now().Sub(n.start)
	return n.Buffer.Write(p)
}

func TestUpgradeOnlyRefusedClientDialsWait(t *testing.T) {
	for name, cause := range map[string]error{"DNS": &net.DNSError{Err: "no such host", Name: "absent.invalid", IsNotFound: true}, "reset": &net.OpError{Op: "dial", Err: syscall.ECONNRESET}, "read refused": &net.OpError{Op: "read", Err: syscall.ECONNREFUSED}, "bare errno": syscall.ECONNREFUSED, "mixed": errors.Join(refusedDial(), errors.New("permission denied")), "wrapped mixed": &url.Error{Op: "connect", URL: "https://fixture.invalid", Err: errors.Join(refusedDial(), syscall.ECONNREFUSED)}} {
		t.Run(name, func(t *testing.T) {
			cfg := shimConfig(t, newSigner(t).PublicKey(), "git-receive-pack 'r.git'")
			cfg.WaitForServer = true
			synctest.Test(t, func(t *testing.T) {
				start := (clock.RealClock{}).Now()
				calls := 0
				var diagnostic bytes.Buffer
				cfg.Dial = func(context.Context, string) (net.Conn, error) { calls++; return nil, cause }
				_ = Run(t.Context(), cfg, IO{Input: io.NopCloser(strings.NewReader("")), Output: io.Discard, Diagnostics: &diagnostic})
				if calls != 1 || !(clock.RealClock{}).Now().Equal(start) || diagnostic.Len() != 0 {
					t.Fatal("retried permanent/non-dial failure", calls, diagnostic.String())
				}
			})
		})
	}
	cfg := shimConfig(t, newSigner(t).PublicKey(), "git-upload-pack 'r.git'")
	calls := 0
	cfg.Dial = func(context.Context, string) (net.Conn, error) { calls++; return nil, refusedDial() }
	_ = Run(t.Context(), cfg, IO{Input: io.NopCloser(strings.NewReader("")), Output: io.Discard, Diagnostics: io.Discard})
	if calls != 1 {
		t.Fatal("forge caller acquired client wait", calls)
	}
}

func TestUpgradeLateListenerConnectsOnceWithoutReadingPushEarly(t *testing.T) {
	for _, verb := range []string{"git-receive-pack", "git-upload-pack"} {
		t.Run(verb, func(t *testing.T) { checkUpgradeListener(t, verb) })
	}
}

func checkUpgradeListener(t *testing.T, verb string) {
	t.Helper()
	host := newSigner(t)
	cfg := shimConfig(t, host.PublicKey(), verb+" 'r.git'")
	cfg.WaitForServer = true
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	var serving net.Listener
	done := make(chan struct{})
	calls := 0
	input := &upgradeUnread{Reader: strings.NewReader("")}
	cfg.Dial = func(ctx context.Context, _ string) (net.Conn, error) {
		calls++
		c, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
		if calls == 1 {
			if err == nil {
				t.Fatal("expected real initial refusal")
			}
			refused := err
			serving, err = net.Listen("tcp", address)
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				defer close(done)
				c, err := serving.Accept()
				if err == nil {
					servePushResult(host, true, func() {}, 0)(c)
				}
			}()
			return nil, refused
		}
		if input.read {
			t.Error("push input consumed before connection")
		}
		return c, err
	}
	var diagnostic bytes.Buffer
	err = Run(t.Context(), cfg, IO{Input: input, Output: io.Discard, Diagnostics: &diagnostic})
	if serving != nil {
		_ = serving.Close()
		<-done
	}
	if err != nil || calls != 2 || diagnostic.Len() != 0 {
		t.Fatal("late listener failed or duplicated", err, calls, diagnostic.String())
	}
}

type upgradeUnread struct {
	io.Reader
	read bool
}

func (r *upgradeUnread) Read(p []byte) (int, error) { r.read = true; return r.Reader.Read(p) }
func (*upgradeUnread) Close() error                 { return nil }

func TestUpgradeAuthenticatedFailuresNeverReconnect(t *testing.T) {
	host, other := newSigner(t), newSigner(t)
	for i, serve := range []func(net.Conn){func(c net.Conn) { _ = c.Close() }, serveThenDrop(host, true), serveThenDrop(host, false), serveThenDrop(other, true), serveRefusing(host, true), serveAmbiguousStart(host)} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			cfg := shimConfig(t, host.PublicKey(), "git-receive-pack 'r.git'")
			cfg.WaitForServer = true
			calls := 0
			cfg.Dial = func(context.Context, string) (net.Conn, error) { calls++; return loopback(t, serve) }
			var diagnostic bytes.Buffer
			err := Run(t.Context(), cfg, IO{Input: io.NopCloser(strings.NewReader("")), Output: io.Discard, Diagnostics: &diagnostic})
			if err == nil || calls != 1 || diagnostic.Len() != 0 {
				t.Fatal("retried a connected/identity failure", err, calls, diagnostic.String())
			}
		})
	}
}

func checkUpgradeNotice(t *testing.T, notice *upgradeNotice, limit time.Duration, err error) {
	t.Helper()
	want := ""
	if limit >= 2*time.Second {
		want = "Server is not answering; trying again for up to 75 s.\n"
	}
	if notice.String() != want {
		t.Fatal("notice count", notice.String())
	}
	if want != "" && notice.at != 2*time.Second {
		t.Fatal("notice timing", notice.at)
	}
	if limit == 75*time.Second && publicerr.Classify(err).Reason() != "Server is not answering." {
		t.Fatal("wrong exhaustion message", err)
	}
}

func TestUpgradeNoticeDuringDialAndUnpinnedEndpoint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := (clock.RealClock{}).Now()
		notice := &upgradeNotice{start: start}
		calls := 0
		cfg := Config{WaitForServer: true, Dial: func(ctx context.Context, _ string) (net.Conn, error) {
			calls++
			if calls == 1 {
				return nil, refusedDial()
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		_, err := cfg.connect(ctx, notice)
		if !errors.Is(err, context.DeadlineExceeded) || calls != 2 || notice.at != 2*time.Second || notice.String() != serverWaitNotice+"\n" {
			t.Fatal("dial hid notice or cancellation", err, calls, notice.at, notice.String())
		}
	})
	cfg := shimConfig(t, newSigner(t).PublicKey(), "git-receive-pack 'r.git'")
	cfg.Host = "unrecognized.invalid"
	cfg.WaitForServer = true
	cfg.Dial = func(context.Context, string) (net.Conn, error) {
		t.Error("untrusted endpoint dialed")
		return nil, refusedDial()
	}
	err := PushDiagnostic(Run(t.Context(), cfg, IO{Input: io.NopCloser(strings.NewReader("")), Output: io.Discard, Diagnostics: io.Discard}))
	if publicerr.Classify(err).Reason() != ReasonNoPin {
		t.Fatal("untrusted endpoint was a server wait", err)
	}
}
