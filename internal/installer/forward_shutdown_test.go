package installer

import (
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/iotest"

	"k8s.io/apimachinery/pkg/util/httpstream"
)

type failedForwardStream struct {
	httpstream.Stream
	err   error
	reset *atomic.Bool
}

func TestForwardingCopyFailuresCloseStream(t *testing.T) {
	for _, cause := range []error{syscall.ECONNRESET, &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}, io.ErrUnexpectedEOF} {
		var reset atomic.Bool
		stream := &forwardingStream{Stream: failedForwardStream{reset: &reset}, connection: &atomic.Bool{}}
		_, err := io.Copy(stream, iotest.ErrReader(cause))
		if !errors.Is(err, net.ErrClosed) || !reset.Load() {
			t.Fatal("failed local copy did not close the forwarded request quietly", cause, err, reset.Load())
		}
	}
	var reset atomic.Bool
	stream := &forwardingStream{Stream: failedForwardStream{err: syscall.ECONNRESET, reset: &reset}, connection: &atomic.Bool{}}
	if _, err := io.Copy(stream, io.LimitReader(strings.NewReader("request"), 7)); !errors.Is(err, net.ErrClosed) || !reset.Load() {
		t.Fatal("remote write failure did not close the forwarded request quietly", err, reset.Load())
	}
	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()
	stream.owner = &forwardingDialer{}
	if _, err := io.Copy(local, stream); !errors.Is(err, net.ErrClosed) {
		t.Fatal("remote read failure reaches native unhandled-error log", err)
	}
}

func (s failedForwardStream) Write([]byte) (int, error) { return 0, s.err }
func (s failedForwardStream) Read([]byte) (int, error)  { return 0, s.err }
func (s failedForwardStream) Reset() error {
	if s.reset != nil {
		s.reset.Store(true)
	}
	return nil
}

func TestForwardingBrokenPipeIsOrdinaryClosure(t *testing.T) {
	for _, cause := range []error{syscall.EPIPE, &net.OpError{Op: "write", Net: "tcp", Err: syscall.EPIPE}} {
		stream := forwardingStream{Stream: failedForwardStream{err: cause}, connection: &atomic.Bool{}}
		_, err := stream.Write([]byte("request"))
		// client-go's forwarder excludes this closure text from HandleError.
		if !errors.Is(err, net.ErrClosed) || !strings.Contains(strings.ToLower(err.Error()), "use of closed network connection") {
			t.Fatal("broken pipe reaches native unhandled-error log", err)
		}
	}
	cause := errors.New("stream rejected")
	_, err := (&forwardingStream{Stream: failedForwardStream{err: cause}, connection: &atomic.Bool{}}).Write(nil)
	if !errors.Is(err, cause) {
		t.Fatal("unexpected forwarding error hidden", err)
	}
}
