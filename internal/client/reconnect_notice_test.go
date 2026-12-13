package client

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestReconnectNoticeDuringPendingDial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var diagnostic bytes.Buffer
		calls := 0
		native := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			calls++
			if calls == 1 {
				return nil, refusedConnection()
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		c, err := New(Config{Options: Options{URL: "https://listener.invalid"}, Transport: native, Diagnostic: &diagnostic})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { _, _, err := c.Call(ctx, definition(t, "run_cancel"), json.RawMessage(`{}`)); done <- err }()
		time.Sleep(2 * time.Second) //nolint:forbidigo // synctest owns this clock.
		synctest.Wait()
		if diagnostic.String() != reconnectNotice+"\n" {
			t.Errorf("after 2s and %d dials: diagnostic=%q", calls, diagnostic.String())
		}
		cancel()
		<-done
	})
}
