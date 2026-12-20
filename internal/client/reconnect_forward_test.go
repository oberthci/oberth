package client

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

// The native HTTP/TLS stack writes a ClientHello before the forwarded peer
// closes. The read wrapper also models the reset returned by a TCP forward.
func forwardGapClient(t *testing.T, cause error, gap time.Duration) (*Client, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	c, _, requests := stalledTLSClient(t, 0, time.Second, 0)
	native := c.http.Transport.(*http.Transport)
	dial := native.DialContext
	attempts := &atomic.Int32{}
	started := c.now()
	native.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		attempts.Add(1)
		if c.now().Sub(started) >= gap {
			return dial(ctx, network, address)
		}
		conn, peer := net.Pipe()
		go closeAfterClientHello(peer)
		return &forwardEndConn{Conn: conn, cause: cause}, nil
	}
	return c, attempts, requests
}

func closeAfterClientHello(peer net.Conn) {
	defer peer.Close()
	var header [5]byte
	if _, err := io.ReadFull(peer, header[:]); err == nil {
		_, _ = io.CopyN(io.Discard, peer, int64(binary.BigEndian.Uint16(header[3:])))
	}
}

type forwardEndConn struct {
	net.Conn
	cause error
}

func (c *forwardEndConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if errors.Is(err, io.EOF) {
		return n, c.cause
	}
	return n, err
}

func forwardRead(t *testing.T, c *Client, ctx context.Context, name string) error {
	t.Helper()
	if name == "tasks/get" {
		b := &bridge{client: c}
		_, err := b.direct(ctx, rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: name, Params: json.RawMessage(`{"taskId":"observer"}`)})
		return err
	}
	_, _, err := c.Call(ctx, definition(t, name), json.RawMessage(`{"id":"12345678"}`))
	return err
}

func TestSSHForwardReadHandshakeCloses(t *testing.T) {
	for _, cause := range []error{io.EOF, io.ErrUnexpectedEOF, &net.OpError{Op: "read", Err: syscall.ECONNRESET}} {
		for _, name := range []string{"tasks/get", "run_wait", "run_logs", "run_get"} {
			t.Run(name+"/"+cause.Error(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					c, attempts, requests := forwardGapClient(t, cause, 15*time.Second)
					var diagnostic bytes.Buffer
					c.diagnostic = &diagnostic
					started := c.now()
					err := forwardRead(t, c, t.Context(), name)
					if err != nil || c.now().Sub(started) != 15*time.Second || attempts.Load() != 16 || requests.Load() != 1 || diagnostic.String() != reconnectNotice+"\n" {
						t.Fatalf("attempts=%d requests=%d elapsed=%s diagnostic=%q error=%v", attempts.Load(), requests.Load(), c.now().Sub(started), diagnostic.String(), err)
					}
				})
			})
		}
	}
}

func TestSSHForwardHandshakeNeverRepeatsChanges(t *testing.T) {
	for _, d := range apicontract.Definitions(apicontract.Bindings{}) {
		if !d.Mutation {
			continue
		}
		t.Run(d.Name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, attempts, requests := forwardGapClient(t, io.EOF, 15*time.Second)
				started := c.now()
				_, _, err := c.Call(t.Context(), d, json.RawMessage(`{}`))
				if err == nil || !IsOutcomeUnknown(err) || attempts.Load() != 1 || requests.Load() != 0 || c.now() != started {
					t.Fatal("changing tool repeated after handshake close", attempts.Load(), requests.Load(), err)
				}
			})
		})
	}
}

func TestSSHForwardDirectChangesAndUnknownMethodsAreNotReads(t *testing.T) {
	for _, req := range []rpcRequest{
		{Method: "tasks/update"}, {Method: "tasks/cancel"}, {Method: "notifications/initialized"},
		{Method: "initialize"},
		{Method: "tools/call", Params: json.RawMessage(`{"name":"fixture_unknown"}`)},
		{Method: "tools/call", Params: json.RawMessage(`{"name":"run_resume"}`)},
	} {
		t.Run(req.Method+string(req.Params), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, attempts, requests := forwardGapClient(t, io.EOF, 15*time.Second)
				req.JSONRPC, req.ID = "2.0", json.RawMessage(`1`)
				b := &bridge{client: c}
				_, err := b.direct(t.Context(), req)
				if err == nil || attempts.Load() != 1 || requests.Load() != 0 {
					t.Fatal(attempts.Load(), requests.Load(), err)
				}
			})
		})
	}
}

// A session that starts behind a forward while the server restarts waits for it.
func TestSSHForwardStartWaits(t *testing.T) {
	for _, method := range []string{"server/discover", "ping", "tools/list", "skills/list", "skills/get", "resources/list", "resources/read"} {
		t.Run(method, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, attempts, requests := forwardGapClient(t, io.EOF, 15*time.Second)
				started := c.now()
				b := &bridge{client: c}
				_, err := b.direct(t.Context(), rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: method})
				if err != nil || c.now().Sub(started) != 15*time.Second || attempts.Load() != 16 || requests.Load() != 1 {
					t.Fatal(attempts.Load(), requests.Load(), c.now().Sub(started), err)
				}
			})
		})
	}
	t.Run("host", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			c, _, requests := forwardGapClient(t, io.EOF, 15*time.Second)
			cfg := bridgeProfile(t, c.http.Transport)
			cfg.Config.Now, cfg.Config.Wait = nil, nil
			p := newBridgePeer(t, cfg)
			p.hostSend(1, "initialize", map[string]any{"protocolVersion": "2025-11-25", "clientInfo": map[string]string{"name": "example-host", "version": "1"}})
			var reply struct{ Error any }
			data := <-p.frames
			if json.Unmarshal(data, &reply) != nil || reply.Error != nil || requests.Load() == 0 {
				t.Fatalf("a start behind a forward was refused: %s", data)
			}
		})
	})
}

func TestSSHForwardReadCancellationAndMaintenance(t *testing.T) {
	for _, mode := range []string{"cancel", "deadline", "maintenance"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, attempts, requests := forwardGapClient(t, io.EOF, 15*time.Second)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				want := 1500 * time.Millisecond
				switch mode {
				case "cancel":
					time.AfterFunc(want, cancel)
				case "deadline":
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(ctx, want)
					defer stop()
				case "maintenance":
					ctx = WithoutReconnect(ctx)
					want = 0
				}
				started := c.now()
				err := forwardRead(t, c, ctx, "tasks/get")
				if err == nil || c.now().Sub(started) != want || requests.Load() != 0 || attempts.Load() > 2 {
					t.Fatal(c.now().Sub(started), attempts.Load(), requests.Load(), err)
				}
			})
		})
	}
}

func TestSSHForwardBridgeTaskGetUsesReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, attempts, requests := forwardGapClient(t, io.EOF, time.Second)
		cfg := bridgeProfile(t, c.http.Transport)
		cfg.Config.Now, cfg.Config.Wait = nil, nil
		p := newBridgePeer(t, cfg)
		p.send(1, "tasks/get", map[string]any{"taskId": "observer"})
		var reply struct{ Error any }
		if json.Unmarshal(p.frame(), &reply) != nil || reply.Error != nil || attempts.Load() != 2 || requests.Load() != 1 {
			t.Fatal("bridge task did not recover", attempts.Load(), requests.Load(), reply.Error)
		}
	})
}

func TestSSHForwardHandshakePermanentErrorsStop(t *testing.T) {
	for _, cause := range []error{x509.UnknownAuthorityError{}, x509.HostnameError{Certificate: &x509.Certificate{}, Host: "other.test"}, &net.OpError{Op: "remote error", Err: errors.New("tls: bad certificate")}, errors.Join(io.EOF, x509.UnknownAuthorityError{}), errors.Join(io.EOF, context.Canceled)} {
		t.Run(cause.Error(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, attempts, requests := forwardGapClient(t, cause, 15*time.Second)
				started := c.now()
				err := forwardRead(t, c, t.Context(), "tasks/get")
				if err == nil || attempts.Load() != 1 || requests.Load() != 0 || c.now() != started {
					t.Fatal("permanent handshake error retried", attempts.Load(), requests.Load(), err)
				}
			})
		})
	}
}

func TestSSHForwardHTTPRoutesKeepTheirScope(t *testing.T) {
	calls := map[string]func(context.Context, *Client) error{
		"secret write": func(ctx context.Context, c *Client) error {
			_, err := c.PutSecret(ctx, apicontract.SecretPutArgs{Secret: "registry/key"}, []byte("fixture"))
			return err
		},
		"backup read": func(ctx context.Context, c *Client) error {
			body, err := c.DatabaseBackup(ctx, 0, false)
			if err == nil {
				_ = body.Close()
			}
			return err
		},
		"enrollment": func(ctx context.Context, c *Client) error {
			resp, err := c.request(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"uplink_redeem"}}`))
			if err == nil {
				_ = resp.Body.Close()
			}
			return err
		},
		"maintenance": func(ctx context.Context, c *Client) error { _, err := c.InstallationState(ctx); return err },
		"grants":      func(ctx context.Context, c *Client) error { _, err := c.InstallationDelegations(ctx); return err },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, attempts, requests := forwardGapClient(t, io.EOF, 15*time.Second)
				started := c.now()
				if err := call(t.Context(), c); err == nil || attempts.Load() != 1 || requests.Load() != 0 || c.now() != started {
					t.Fatal("raw route acquired a new retry scope", attempts.Load(), requests.Load(), err)
				}
			})
		})
	}
}
