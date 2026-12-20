package installer

import (
	"bytes"
	"context"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
	for _, mode := range []string{"probe", "backup", "concurrent", "concurrent-reset", "failure"} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSnapshotForwardSuccessLeavesStderrEmpty$", "-test.timeout=1m")
			cmd.Env = append(os.Environ(), "OBERTH_TEST_SNAPSHOT_FORWARD="+mode, "GOMAXPROCS="+strconv.Itoa(runtime.GOMAXPROCS(0)))
			var output, diagnostic bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &diagnostic
			if err := cmd.Run(); err != nil {
				t.Fatal("forwarded snapshot failed", err, output.String(), diagnostic.String())
			}
			want := ""
			if mode == "failure" {
				want = "unavailable: Store connection lost - Check the store Pod and port-forward, then rerun the backup.\n"
			}
			if diagnostic.String() != want {
				t.Fatal("snapshot stderr differs from its outcome", diagnostic.String(), want)
			}
		})
	}
}

func exerciseSnapshotForward(t *testing.T, mode string) {
	t.Helper()
	if mode == "concurrent" || mode == "concurrent-reset" {
		exerciseConcurrentSnapshotForward(t, mode == "concurrent-reset")
		return
	}
	var snapshots atomic.Int64
	server := httptest.NewTLSServer(snapshotForwardHandler(t, mode, &snapshots))
	defer server.Close()
	address, dialer, closeForward := snapshotForward(t, server.Listener.Addr().String())
	defer closeForward()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	client, err := dialer.storeClient(secretstore.Connection{URL: address, ServerName: "example.com", CA: ca})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	request := secretstore.SnapshotRequest{Config: secretstore.Config{AuthMount: "kubernetes"}, JWT: []byte("projection"), Limit: forwardSnapshotSize}
	if mode == "backup" || mode == "failure" {
		exerciseForwardSnapshotBackup(t, client, request, mode)
	} else {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		if available, err := client.SnapshotAvailable(ctx, request); err != nil || !available {
			t.Fatal("large snapshot access not verified before deadline", available, err)
		}
	}
	if snapshots.Load() != 1 {
		t.Fatal("forwarded operation transferred snapshots more than once", snapshots.Load())
	}
}

func exerciseForwardSnapshotBackup(t *testing.T, client *secretstore.Client, request secretstore.SnapshotRequest, mode string) {
	t.Helper()
	out := &countingWriter{out: io.Discard}
	err := client.Snapshot(t.Context(), request, out)
	if mode == "failure" {
		if err == nil || out.n == 0 {
			t.Fatal("truncated forwarded snapshot did not fail after copying data", err, out.n)
		}
		_, _ = fmt.Fprintln(os.Stderr, err)
	} else if err != nil || out.n != forwardSnapshotSize {
		t.Fatal("backup did not transfer the complete snapshot", err, out.n)
	}
}

const forwardSnapshotSize = 8 << 20 // Exceed socket buffers to exercise early close.

func snapshotForwardHandler(t *testing.T, mode string, snapshots *atomic.Int64) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth/kubernetes/login":
			_, _ = io.WriteString(w, `{"auth":{"client_token":"scoped-session"}}`)
		case "/v1/sys/storage/raft/snapshot":
			snapshots.Add(1)
			length := forwardSnapshotSize
			if mode == "probe" {
				length = 1 << 40 // This response cannot finish within the review deadline.
			}
			w.Header().Set("Content-Length", strconv.Itoa(length))
			if mode == "failure" {
				_, _ = io.WriteString(w, "partial snapshot")
				return // net/http closes this truncated response's connection.
			}
			_, err := io.WriteString(w, strings.Repeat("snapshot", forwardSnapshotSize/8))
			if mode == "probe" && err == nil {
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}
		case "/v1/auth/token/revoke-self":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Error("unexpected store request", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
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

func snapshotForward(t *testing.T, remote string) (string, *forwardingDialer, func()) {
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
	return "https://127.0.0.1:" + strconv.Itoa(int(ports[0].Local)), dialer, func() {
		dialer.stop(func() { close(stop) }, done)
		conn.mu.Lock()
		streams := append([]*snapshotForwardStream(nil), conn.streams...)
		conn.mu.Unlock()
		for _, stream := range streams {
			<-stream.copied
		}
	}
}
