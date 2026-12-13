package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestTLSHandshakeAlertNamesStageWithoutRetry(t *testing.T) {
	var handshakes, traced atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("failed handshake reached HTTP") }))
	s.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		handshakes.Add(1)
		return nil, errors.New("mounted server identity unavailable")
	}}
	s.StartTLS()
	defer s.Close()
	c := testClient(t, s.Client().Transport, nil)
	c.endpoint = s.URL
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{TLSHandshakeDone: func(tls.ConnectionState, error) { traced.Add(1) }})
	_, _, err := c.Call(ctx, definition(t, "repo_list"), json.RawMessage(`{}`))
	if got := publicerr.Classify(err).Reason(); got != "TLS connection failed." || handshakes.Load() != 1 || traced.Load() != 1 {
		t.Fatalf("stage=%q handshakes=%d existing-trace=%d", got, handshakes.Load(), traced.Load())
	}
}

func TestTLSFailureClassificationPreservesTrustAndMutationRules(t *testing.T) {
	for _, cause := range []error{
		&net.OpError{Op: "remote error", Err: errors.New("tls: internal error")},
		&net.OpError{Op: "local error", Err: errors.New("tls: bad record MAC")},
		tls.RecordHeaderError{Msg: "invalid TLS record"},
		&tls.CertificateVerificationError{Err: errors.New("unrecognised certificate verification failure")},
		http.ErrSchemeMismatch,
	} {
		if failureClass(cause) != "tls" || retryRequest(cause) {
			t.Fatalf("TLS stage or retry changed: %T", cause)
		}
		if publicerr.Classify(requestFailure(definition(t, "repo_list"), cause)).Reason() != "TLS connection failed." {
			t.Fatal("TLS stage lost")
		}
		if !IsOutcomeUnknown(requestFailure(definition(t, "repo_archive"), cause)) {
			t.Fatal("mutation uncertainty changed")
		}
	}
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{context.Canceled, "cancelled"}, {context.DeadlineExceeded, "deadline"},
		{io.EOF, "connect"}, {&net.OpError{Op: "dial", Err: errors.New("tls: dial failed")}, "connect"},
		{&net.OpError{Op: "remote error", Err: errors.New("not a TLS error")}, "connect"},
		{&net.OpError{Op: "remote error", Err: errors.New("tls: bad certificate")}, "client_cert"},
		{&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}, "authority"},
		{&tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Reason: x509.Expired}}, "expired"},
	} {
		if failureClass(tc.cause) != tc.want {
			t.Fatalf("existing class changed: %T", tc.cause)
		}
	}
}

func TestTLSRecordMismatchNamesStageWithoutRetry(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	c, err := New(Config{Options: Options{URL: "https" + s.URL[len("http"):]}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var dials atomic.Int32
	transport := c.http.Transport.(*http.Transport)
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		dials.Add(1)
		return dial(ctx, network, address)
	}
	_, _, err = c.Call(t.Context(), definition(t, "repo_list"), json.RawMessage(`{}`))
	if publicerr.Classify(err).Reason() != "TLS connection failed." || dials.Load() != 1 {
		t.Fatal("record mismatch lost its stage or retried", err, dials.Load())
	}
}
