package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/api/fake"
)

func TestReviewIdentityRefusalPlainClose(t *testing.T) {
	for _, silent := range []bool{false, true} {
		t.Run(map[bool]string{false: "TLS_alert", true: "plain_close"}[silent], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { reviewIdentityRefusal(t, silent) })
		})
	}
}
func reviewIdentityRefusal(t *testing.T, silent bool) {
	t.Helper()
	serverPEM, serverKey := certificate(t, 1, "listener.test")
	serverCert, err := tls.X509KeyPair(serverPEM, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	certPEM, certKey := certificate(t, 2, "client")
	clientCert, err := tls.X509KeyPair(certPEM, certKey)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(serverPEM) {
		t.Fatal("fixture CA")
	}
	var refusals atomic.Int32
	rt := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12, ServerName: "listener.test", RootCAs: roots, Certificates: []tls.Certificate{clientCert}, Time: fake.NewClock().Now}, DialContext: func(context.Context, string, string) (net.Conn, error) {
		conn, peer := net.Pipe()
		go func() {
			defer peer.Close()
			s := tls.Server(peer, &tls.Config{MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12, Certificates: []tls.Certificate{serverCert}, ClientAuth: tls.RequireAnyClientCert, VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					t.Error("no presented identity")
				}
				refusals.Add(1)
				if silent {
					_ = peer.Close()
				}
				return errors.New("fixture identity revoked")
			}})
			_ = s.Handshake()
		}()
		return conn, nil
	}}
	var diagnostic bytes.Buffer
	c, err := New(Config{Options: Options{URL: "https://listener.test"}, Transport: rt, Diagnostic: &diagnostic})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	start := c.now()
	err = forwardRead(t, c, t.Context(), "tasks/get")
	t.Logf("silent=%v refusals=%d elapsed=%s err=%v notice=%q", silent, refusals.Load(), c.now().Sub(start), err, diagnostic.String())
	if err == nil || refusals.Load() != 1 || c.now().Sub(start) != 0 {
		t.Fatalf("identity refusal did not end immediately")
	}
}

func TestSSHForwardFirstReceivedByteStopsRecovery(t *testing.T) {
	for _, cause := range []error{io.EOF, &net.OpError{Op: "read", Err: syscall.ECONNRESET}} {
		t.Run(cause.Error(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkFirstByteClose(t, cause)
			})
		})
	}
}

func checkFirstByteClose(t *testing.T, cause error) {
	t.Helper()
	var attempts atomic.Int32
	native := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		attempts.Add(1)
		conn, peer := net.Pipe()
		go func() {
			defer peer.Close()
			var header [5]byte
			if _, err := io.ReadFull(peer, header[:]); err != nil {
				return
			}
			if _, err := io.CopyN(io.Discard, peer, int64(binary.BigEndian.Uint16(header[3:]))); err != nil {
				return
			}
			_, _ = peer.Write([]byte{22})
		}()
		return &forwardEndConn{Conn: conn, cause: cause}, nil
	}}
	var diagnostic bytes.Buffer
	c, err := New(Config{Options: Options{URL: "https://listener.test"}, Transport: native, Diagnostic: &diagnostic})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	started := c.now()
	if err := forwardRead(t, c, t.Context(), "tasks/get"); err == nil || attempts.Load() != 1 || c.now() != started || diagnostic.Len() != 0 {
		t.Fatal("post-byte close retried", attempts.Load(), diagnostic.String(), err)
	}
}
