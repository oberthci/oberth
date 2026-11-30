package secretstore_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/oberthci/oberth/internal/secretstore"
)

type probeSnapshot struct {
	io.Reader
	closed, eof bool
}

// The tail can be arbitrarily large. Fail promptly if a probe tries to drain it.
type largeProbeSnapshot struct {
	ctx                     context.Context
	read                    int
	closed, canceledOnClose bool
}

func (s *largeProbeSnapshot) Read(p []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if s.read >= 64<<10 {
		return 0, errors.New("private snapshot tail was read")
	}
	s.read += len(p)
	return len(p), nil
}

func (s *largeProbeSnapshot) Close() error {
	s.closed, s.canceledOnClose = true, errors.Is(s.ctx.Err(), context.Canceled)
	return nil
}

func TestSnapshotAvailabilityBoundsLargeStore(t *testing.T) {
	body, revoked := &largeProbeSnapshot{}, false
	client := availabilityClient(t, snapshotTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/v1/auth/kubernetes/login":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"auth":{"client_token":"scoped-session"}}`))}, nil
		case "/v1/sys/storage/raft/snapshot":
			body.ctx = r.Context()
			return &http.Response{StatusCode: 200, Body: body}, nil
		case "/v1/auth/token/revoke-self":
			revoked = r.Context().Err() == nil
			return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
		default:
			t.Fatal("unexpected path", r.URL.Path)
			return nil, errors.New("unexpected path")
		}
	}))
	available, err := client.SnapshotAvailable(t.Context(), secretstore.SnapshotRequest{Config: config(), JWT: []byte("projection")})
	assertLargeProbe(t, body, available, err)
	if !revoked {
		t.Fatal("bounded probe retained its session")
	}
}

func assertLargeProbe(t *testing.T, body *largeProbeSnapshot, available bool, err error) {
	t.Helper()
	if !available || err != nil || body.read == 0 || body.read > 4<<10 {
		t.Fatal("large-store probe exceeded 4096 bytes or refused access", available, err, body.read)
	}
	if !body.closed || !body.canceledOnClose || t.Context().Err() != nil {
		t.Fatal("bounded probe did not cancel before close independently", body.closed, body.canceledOnClose)
	}
}

func (s *probeSnapshot) Read(p []byte) (int, error) {
	n, err := s.Reader.Read(p)
	s.eof = errors.Is(err, io.EOF)
	return n, err
}
func (s *probeSnapshot) Close() error { s.closed = true; return nil }

func TestSnapshotAvailabilityRequiresReadPermission(t *testing.T) {
	for _, status := range []int{200, 403, 404, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			snapshotAvailability(t, status)
		})
	}
}

func snapshotAvailability(t *testing.T, status int) {
	t.Helper()
	body, revoked := &probeSnapshot{Reader: strings.NewReader("private snapshot bytes")}, false
	probes := 0
	client := availabilityClient(t, snapshotTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/v1/auth/kubernetes/login":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"auth":{"client_token":"scoped-session"}}`))}, nil
		case "/v1/sys/storage/raft/snapshot":
			probes++
			if _, bounded := r.Context().Deadline(); !bounded {
				t.Fatal("snapshot probe discarded the client timeout")
			}
			if r.Method != "GET" || r.Header.Get("X-Vault-Token") != "scoped-session" {
				t.Fatal("snapshot probe used unexpected authority")
			}
			return &http.Response{StatusCode: status, Body: body}, nil
		case "/v1/auth/token/revoke-self":
			revoked = r.Header.Get("X-Vault-Token") == "scoped-session"
			return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
		default:
			t.Fatal("review attempted unrelated authority", r.URL.Path)
			return nil, errors.New("unexpected path")
		}
	}))
	available, err := client.SnapshotAvailable(t.Context(), secretstore.SnapshotRequest{Config: config(), JWT: []byte("projection")})
	if available != (status == 200) || (err != nil) != (status == 503) || !revoked || probes != 1 {
		t.Fatal("snapshot access probe or scoped cleanup was incorrect", available, err, revoked, probes)
	}
	assertProbeConsumed(t, body)
}

func assertProbeConsumed(t *testing.T, body *probeSnapshot) {
	t.Helper()
	if !body.closed || !body.eof {
		t.Fatal("probe did not consume and close the response", body.closed, body.eof)
	}
}

func TestSnapshotAvailabilityRevokesAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	revoked := false
	client := availabilityClient(t, snapshotTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/v1/auth/kubernetes/login":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"auth":{"client_token":"scoped-session"}}`))}, nil
		case "/v1/sys/storage/raft/snapshot":
			cancel()
			return nil, r.Context().Err()
		case "/v1/auth/token/revoke-self":
			revoked = r.Context().Err() == nil
			return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
		default:
			t.Fatal("unexpected path", r.URL.Path)
			return nil, errors.New("unexpected path")
		}
	}))
	available, err := client.SnapshotAvailable(ctx, secretstore.SnapshotRequest{Config: config(), JWT: []byte("projection")})
	if available || !errors.Is(err, context.Canceled) || !revoked {
		t.Fatal("canceled probe retained authority or advertised access", available, err, revoked)
	}
}

func TestSnapshotAvailabilityRejectsInterruptedBody(t *testing.T) {
	for _, status := range []int{200, 403, 404} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			failure := errors.New("private snapshot interrupted")
			body := &probeSnapshot{Reader: iotest.ErrReader(failure)}
			revoked := false
			client := availabilityClient(t, snapshotTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/v1/auth/kubernetes/login":
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"auth":{"client_token":"scoped-session"}}`))}, nil
				case "/v1/sys/storage/raft/snapshot":
					return &http.Response{StatusCode: status, Body: body}, nil
				case "/v1/auth/token/revoke-self":
					revoked = true
					return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
				default:
					t.Fatal("unexpected path", r.URL.Path)
					return nil, errors.New("unexpected path")
				}
			}))
			available, err := client.SnapshotAvailable(t.Context(), secretstore.SnapshotRequest{Config: config(), JWT: []byte("projection")})
			if available || !errors.Is(err, failure) || !body.closed || !revoked {
				t.Fatal("interrupted snapshot was accepted or retained authority", available, err, body.closed, revoked)
			}
			if strings.Contains(err.Error(), "private snapshot") {
				t.Fatal("probe diagnostic exposed response data", err)
			}
		})
	}
}

func availabilityClient(t *testing.T, transport http.RoundTripper) *secretstore.Client {
	t.Helper()
	client, err := secretstore.New(secretstore.Connection{URL: "https://store.test", Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}
