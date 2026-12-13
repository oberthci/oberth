package client

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/http2"

	"github.com/oberthci/oberth/internal/apicontract"
)

const emptyResult = `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{}}}`

// Go repeats a sent request inside one Do call when an HTTP/2 peer resets its
// stream with PROTOCOL_ERROR, so the client must never negotiate HTTP/2.
func TestNativeHTTP2TransportSendsMutationOnce(t *testing.T) {
	certificates := httptest.NewTLSServer(http.NotFoundHandler())
	defer certificates.Close()
	config := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: certificates.TLS.Certificates, NextProtos: []string{"h2", "http/1.1"}}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", config)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var applied atomic.Int32
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go applyMutations(conn.(*tls.Conn), &applied)
		}
	}()
	for name, prepare := range map[string]func(*http.Transport){
		"forced":   func(tr *http.Transport) { tr.ForceAttemptHTTP2 = true },
		"selected": func(tr *http.Transport) { tr.Protocols = new(http.Protocols); tr.Protocols.SetHTTP2(true) },
	} {
		t.Run(name, func(t *testing.T) {
			applied.Store(0)
			native := certificates.Client().Transport.(*http.Transport).Clone()
			defer native.CloseIdleConnections()
			prepare(native)
			c, err := New(Config{Options: Options{URL: "https://" + listener.Addr().String()}, Transport: native})
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			_, _, err = c.Call(ctx, definition(t, "run_cancel"), json.RawMessage(`{"id":"12345678"}`))
			if err != nil || applied.Load() != 1 {
				t.Fatalf("server applied %d mutations, error=%v", applied.Load(), err)
			}
		})
	}
}

// applyMutations counts whole requests. HTTP/2 peers reset each one afterwards.
func applyMutations(conn *tls.Conn, applied *atomic.Int32) {
	defer conn.Close()
	if conn.Handshake() != nil {
		return
	}
	if conn.ConnectionState().NegotiatedProtocol != "h2" {
		request, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, request.Body)
		applied.Add(1)
		reply := &http.Response{StatusCode: 200, ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(emptyResult)), ContentLength: int64(len(emptyResult))}
		_ = reply.Write(conn)
		return
	}
	if _, err := io.ReadFull(conn, make([]byte, len(http2.ClientPreface))); err != nil {
		return
	}
	framer := http2.NewFramer(conn, conn)
	_ = framer.WriteSettings()
	for {
		frame, err := framer.ReadFrame()
		if err != nil {
			return
		}
		if data, ok := frame.(*http2.DataFrame); ok && data.StreamEnded() {
			applied.Add(1)
			_ = framer.WriteRSTStream(data.StreamID, http2.ErrCodeProtocol)
		}
	}
}

// Go repeats a replayable request when a reused connection ends without one
// reply byte. Every changing call must reach that server once; a GET twice.
func TestReusedConnectionSendsChangesOnce(t *testing.T) {
	calls := map[string]func(*Client) error{
		"secret_put route": func(c *Client) error {
			_, err := c.PutSecret(t.Context(), apicontract.SecretPutArgs{Secret: "registry/key"}, []byte("fixture"))
			return err
		},
		"admin_audit_record route": func(c *Client) error {
			_, err := c.RecordInstallation(t.Context(), apicontract.AdminAuditRecordArgs{})
			return err
		},
		"database backup": func(c *Client) error { _, err := c.DatabaseBackup(t.Context(), 0, false); return err },
		"enrollment": func(c *Client) error {
			response, err := c.request(t.Context(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"uplink_redeem"}}`))
			if err == nil {
				_ = response.Body.Close()
			}
			return err
		},
		"no body": func(c *Client) error { return sendWithoutBody(t, c, http.MethodPost) },
	}
	for _, d := range apicontract.Definitions(apicontract.Bindings{}) {
		if d.Mutation {
			calls[d.Name] = func(c *Client) error {
				_, _, err := c.Call(t.Context(), d, json.RawMessage(`{}`))
				return err
			}
		}
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) { checkReusedConnection(t, call, 1) })
	}
	t.Run("read control", func(t *testing.T) {
		checkReusedConnection(t, func(c *Client) error { return sendWithoutBody(t, c, http.MethodGet) }, 2)
	})
}

func sendWithoutBody(t *testing.T, c *Client, method string) error {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), method, c.endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := c.authenticatedRequest(request)
	if err == nil {
		_ = response.Body.Close()
	}
	return err
}

func checkReusedConnection(t *testing.T, call func(*Client) error, want int32) {
	t.Helper()
	var received, reused atomic.Int32
	var first atomic.Pointer[string]
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if first.CompareAndSwap(nil, &r.RemoteAddr) {
			return
		}
		received.Add(1)
		if r.RemoteAddr == *first.Load() {
			reused.Add(1)
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer server.Close()
	c, err := New(Config{Options: Options{URL: server.URL}, Transport: server.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err = sendWithoutBody(t, c, http.MethodGet); err != nil {
		t.Fatal(err)
	}
	if err = call(c); err == nil || received.Load() != want || reused.Load() != 1 {
		t.Fatalf("received=%d on reused=%d, want %d; error=%v", received.Load(), reused.Load(), want, err)
	}
}
