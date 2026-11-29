package secretstore_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/secretstore"
)

type unreadSnapshot struct{ closed bool }

func (*unreadSnapshot) Read([]byte) (int, error) { panic("review read private snapshot bytes") }
func (s *unreadSnapshot) Close() error           { s.closed = true; return nil }

func TestSnapshotAvailabilityRequiresReadPermission(t *testing.T) {
	for _, status := range []int{200, 403, 404, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			snapshotAvailability(t, status)
		})
	}
}

func snapshotAvailability(t *testing.T, status int) {
	t.Helper()
	body, revoked := &unreadSnapshot{}, false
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
	if available != (status == 200) || (err != nil) != (status == 503) || !body.closed || !revoked || probes != 1 {
		t.Fatal("snapshot access probe or scoped cleanup was incorrect", available, err, body.closed, revoked, probes)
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

func availabilityClient(t *testing.T, transport http.RoundTripper) *secretstore.Client {
	t.Helper()
	client, err := secretstore.New(secretstore.Connection{URL: "https://store.test", Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}
