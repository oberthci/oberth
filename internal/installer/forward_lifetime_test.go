package installer

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"testing"

	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/client-go/tools/portforward"
)

// Run the native client-go copier in a subprocess so its actual stderr,
// including asynchronous diagnostics, is checked without replacing log handlers.
func TestStoreForwardNormalCloseIsQuiet(t *testing.T) {
	if mode := os.Getenv("OBERTH_TEST_FORWARD_CLOSE"); mode != "" {
		exerciseForwardClose(t, mode)
		return
	}
	t.Parallel()
	for _, mode := range []string{"reset", "owner", "local-reset", "unexpected"} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestStoreForwardNormalCloseIsQuiet$", "-test.timeout=30s")
		cmd.Env = append(os.Environ(), "OBERTH_TEST_FORWARD_CLOSE="+mode)
		var output, diagnostic bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &diagnostic
		if err := cmd.Run(); err != nil {
			t.Fatal("native forwarding lifecycle failed", mode, err, output.String(), diagnostic.String())
		}
		if diagnostic.Len() != 0 {
			t.Fatal("native forwarding copy printed stderr", mode, diagnostic.String())
		}
	}
}

type lifetimeDialer struct{ conn httpstream.Connection }

func (d lifetimeDialer) Dial(...string) (httpstream.Connection, string, error) {
	return d.conn, portforward.PortForwardProtocolV1Name, nil
}

type lifetimeConnection struct {
	httpstream.Connection
	data *lifetimeStream
	done chan bool
}

func (c lifetimeConnection) CreateStream(headers http.Header) (httpstream.Stream, error) {
	if headers.Get("streamType") == "data" {
		return c.data, nil
	}
	return lifetimeErrorStream{}, nil
}

func (c lifetimeConnection) CloseChan() <-chan bool             { return c.done }
func (c lifetimeConnection) Close() error                       { close(c.done); return nil }
func (c lifetimeConnection) RemoveStreams(...httpstream.Stream) {}

type lifetimeErrorStream struct{ httpstream.Stream }

func (lifetimeErrorStream) Read([]byte) (int, error) { return 0, io.EOF }
func (lifetimeErrorStream) Close() error             { return nil }

type lifetimeStream struct {
	httpstream.Stream
	mode                   string
	started, reset, copied chan struct{}
	resetOnce              sync.Once
}

func (s *lifetimeStream) Read([]byte) (int, error) {
	<-s.started
	if s.mode != "reset" {
		<-s.copied
	}
	return 0, io.EOF
}

func (s *lifetimeStream) Write(data []byte) (int, error) {
	close(s.started)
	if s.mode == "local-reset" {
		return len(data), nil
	}
	if s.mode != "unexpected" {
		<-s.reset
	}
	return 0, io.EOF
}

func (s *lifetimeStream) Close() error { close(s.copied); return nil }
func (s *lifetimeStream) Reset() error {
	s.resetOnce.Do(func() { close(s.reset) })
	return nil
}

func exerciseForwardClose(t *testing.T, mode string) {
	t.Helper()
	data := &lifetimeStream{mode: mode, started: make(chan struct{}), reset: make(chan struct{}), copied: make(chan struct{})}
	conn := lifetimeConnection{data: data, done: make(chan bool)}
	stop, ready, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	dialer := &forwardingDialer{Dialer: lifetimeDialer{conn}}
	forward, err := portforward.NewOnAddresses(dialer, []string{"127.0.0.1"}, []string{"0:8200"}, stop, ready, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	go func() { defer close(done); result <- forward.ForwardPorts() }()
	<-ready
	ports, err := forward.GetPorts()
	if err != nil || len(ports) != 1 {
		t.Fatal("forwarding port missing", err)
	}
	local, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", "127.0.0.1:"+strconv.Itoa(int(ports[0].Local)))
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	if _, err := local.Write([]byte("final TLS close bytes")); err != nil {
		t.Fatal(err)
	}
	if mode == "local-reset" {
		<-data.started // Keep the native local copier reading when the peer resets.
		if err := local.(*net.TCPConn).SetLinger(0); err != nil {
			t.Fatal(err)
		}
		if err := local.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "owner" {
		<-data.started
		dialer.stop(func() {
			_ = data.Reset() // Transport cancellation releases the write first.
			<-data.copied
			close(stop)
		}, done)
	} else {
		<-data.copied // The copy goroutine has finished reporting any error.
		close(stop)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}
