package installer

import (
	"bytes"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/secretstore"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/client-go/tools/portforward"
)

// Exercise actual TCP/TLS and the native client-go copier. Keep stderr and its
// default error handlers intact, and wait for asynchronous copy diagnostics.
func TestSnapshotForwardSuccessLeavesStderrEmpty(t *testing.T) {
	if mode := os.Getenv("OBERTH_TEST_SNAPSHOT_FORWARD"); mode != "" {
		exerciseSnapshotForward(t, mode)
		return
	}
	t.Parallel()
	for _, mode := range []string{"probe", "backup"} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSnapshotForwardSuccessLeavesStderrEmpty$", "-test.timeout=30s")
			cmd.Env = append(os.Environ(), "OBERTH_TEST_SNAPSHOT_FORWARD="+mode)
			var output, diagnostic bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &diagnostic
			if err := cmd.Run(); err != nil {
				t.Fatal("forwarded snapshot failed", err, output.String(), diagnostic.String())
			}
			if diagnostic.Len() != 0 {
				t.Fatal("successful snapshot printed stderr", diagnostic.String())
			}
		})
	}
}

func exerciseSnapshotForward(t *testing.T, mode string) {
	t.Helper()
	const size = 8 << 20 // Exceed socket buffers so an unread close resets TCP.
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth/kubernetes/login":
			_, _ = io.WriteString(w, `{"auth":{"client_token":"scoped-session"}}`)
		case "/v1/sys/storage/raft/snapshot":
			w.Header().Set("Content-Length", strconv.Itoa(size))
			_, _ = io.WriteString(w, strings.Repeat("snapshot", size/8))
		case "/v1/auth/token/revoke-self":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Error("unexpected store request", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	address, closeForward := snapshotForward(t, server.Listener.Addr().String())
	defer closeForward()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	client, err := secretstore.New(secretstore.Connection{URL: address, ServerName: "example.com", CA: ca})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	request := secretstore.SnapshotRequest{Config: secretstore.Config{AuthMount: "kubernetes"}, JWT: []byte("projection"), Limit: size}
	if available, err := client.SnapshotAvailable(t.Context(), request); err != nil || !available {
		t.Fatal("snapshot access not verified", available, err)
	}
	if mode == "backup" {
		if err := client.Snapshot(t.Context(), request, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
}

type snapshotForwardConnection struct {
	httpstream.Connection
	address string
	done    chan bool
	mu      sync.Mutex
	streams []*snapshotForwardStream
}

func (c *snapshotForwardConnection) CreateStream(headers http.Header) (httpstream.Stream, error) {
	if headers.Get("streamType") != "data" {
		return lifetimeErrorStream{}, nil
	}
	remote, err := net.Dial("tcp", c.address)
	if err != nil {
		return nil, err
	}
	stream := &snapshotForwardStream{Conn: remote, copied: make(chan struct{})}
	c.mu.Lock()
	c.streams = append(c.streams, stream)
	c.mu.Unlock()
	return stream, nil
}

func (c *snapshotForwardConnection) CloseChan() <-chan bool           { return c.done }
func (*snapshotForwardConnection) RemoveStreams(...httpstream.Stream) {}
func (c *snapshotForwardConnection) Close() error {
	close(c.done)
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, stream := range c.streams {
		_ = stream.Reset()
	}
	return nil
}

type snapshotForwardStream struct {
	net.Conn
	copied chan struct{}
}

func (s *snapshotForwardStream) Headers() http.Header { return nil }
func (s *snapshotForwardStream) Identifier() uint32   { return 0 }
func (s *snapshotForwardStream) Reset() error         { return s.Conn.Close() }
func (s *snapshotForwardStream) Close() error {
	defer close(s.copied) // Native local copier has finished logging.
	return s.Conn.(*net.TCPConn).CloseWrite()
}

func snapshotForward(t *testing.T, remote string) (string, func()) {
	t.Helper()
	conn := &snapshotForwardConnection{address: remote, done: make(chan bool)}
	dialer := &forwardingDialer{Dialer: lifetimeDialer{conn}}
	stop, ready, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	forward, err := portforward.NewOnAddresses(dialer, []string{"127.0.0.1"}, []string{"0:8200"}, stop, ready, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(done)
		if err := forward.ForwardPorts(); err != nil {
			t.Error(err)
		}
	}()
	<-ready
	ports, err := forward.GetPorts()
	if err != nil || len(ports) != 1 {
		t.Fatal("forwarding port missing", err)
	}
	return "https://127.0.0.1:" + strconv.Itoa(int(ports[0].Local)), func() {
		dialer.stop(func() { close(stop) }, done)
		conn.mu.Lock()
		streams := append([]*snapshotForwardStream(nil), conn.streams...)
		conn.mu.Unlock()
		for _, stream := range streams {
			<-stream.copied
		}
	}
}
