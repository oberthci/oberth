package client

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestTaskRecoveryKeepsRenewedCertificate(t *testing.T) {
	for _, file := range []string{"certificate", "token", "key", "removed certificate"} {
		t.Run("lost reply/"+file, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkTaskRecoveryIdentity(t, file) })
		})
	}
}

func checkTaskRecoveryIdentity(t *testing.T, file string) {
	t.Helper()
	cfg, peers, _, _, _ := tlsBridgeConfig(t)
	var calls atomic.Int32
	c := taskRecoveryIdentityClient(t, &calls)
	clockBase, certBase := c.now(), cfg.Config.Now()
	c.now = func() time.Time { return certBase.Add((Config{}).Time().Sub(clockBase)) }
	dir := filepath.Join(cfg.Base, cfg.Profile)
	c.certificate, c.keyFile = filepath.Join(dir, "admin.crt"), filepath.Join(dir, "admin.key")
	c.tokenFile = filepath.Join(dir, "token")
	change := taskRecoveryIdentityChange(t, file, cfg, peers)
	wait := c.wait
	changed := false
	c.wait = func(ctx context.Context, d time.Duration) error {
		if !changed {
			changed = true
			if err := change(ctx); err != nil {
				return err
			}
		}
		return wait(ctx, d)
	}
	_, err := (&bridge{client: c}).direct(t.Context(), taskFixtureRequest())
	if file == "certificate" {
		if err != nil || calls.Load() != 2 {
			t.Fatalf("renewal stopped recovery: calls=%d err=%v", calls.Load(), err)
		}
	} else if err == nil || calls.Load() != 1 {
		t.Fatalf("changed identity repeated a read: calls=%d err=%v", calls.Load(), err)
	}
}

func taskRecoveryIdentityClient(t *testing.T, calls *atomic.Int32) *Client {
	t.Helper()
	c, _ := lostTaskClient(t, io.EOF, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			panic(http.ErrAbortHandler)
		}
		taskReply(w)
	}, nil)
	return c
}

func taskRecoveryIdentityChange(t *testing.T, file string, cfg BridgeConfig, peers chan int64) func(context.Context) error {
	t.Helper()
	dir := filepath.Join(cfg.Base, cfg.Profile)
	return func(ctx context.Context) error {
		switch file {
		case "certificate":
			renewBridgeIdentity(ctx, t, cfg, peers)
			return nil
		case "token":
			return WritePrivate(filepath.Join(dir, "token"), []byte("replacement"))
		case "key":
			return WritePrivate(filepath.Join(dir, "admin.key"), []byte("replacement"))
		case "removed certificate":
			return os.Remove(filepath.Join(dir, "admin.crt"))
		}
		t.Fatal("unknown identity mutation", file)
		return nil
	}
}
