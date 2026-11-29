package installer

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"syscall"

	"k8s.io/apimachinery/pkg/util/httpstream"
)

// A closed forwarding peer is an ordinary disconnect. Normalize its write
// error so the native forwarder handles it as closure without a global log.
type forwardingDialer struct {
	httpstream.Dialer
	closing atomic.Bool
}

func (d *forwardingDialer) Dial(protocols ...string) (httpstream.Connection, string, error) {
	conn, protocol, err := d.Dialer.Dial(protocols...)
	if err != nil {
		return nil, protocol, err
	}
	return &forwardingConnection{Connection: conn, closing: &d.closing}, protocol, nil
}

func (d *forwardingDialer) stop(cancel context.CancelFunc, done <-chan struct{}) {
	// Cancellation can close the transport before ForwardPorts closes its
	// connection. Publish ownership of shutdown before either can unblock a write.
	d.closing.Store(true)
	cancel()
	<-done
}

type forwardingConnection struct {
	httpstream.Connection
	closing *atomic.Bool
}

func (c *forwardingConnection) Close() error {
	c.closing.Store(true)
	return c.Connection.Close()
}

func (c *forwardingConnection) CreateStream(headers http.Header) (httpstream.Stream, error) {
	stream, err := c.Connection.CreateStream(headers)
	if err != nil {
		return nil, err
	}
	return &forwardingStream{Stream: stream, connection: c.closing}, nil
}

type forwardingStream struct {
	httpstream.Stream
	connection *atomic.Bool
	reset      atomic.Bool
}

func (s *forwardingStream) Reset() error {
	s.reset.Store(true)
	return s.Stream.Reset()
}

func (s *forwardingStream) Write(data []byte) (int, error) {
	n, err := s.Stream.Write(data)
	// client-go resets the data stream before its local copy goroutine has
	// necessarily finished. Only an EOF caused by our teardown is closure;
	// an EOF from a live stream remains an unexpected forwarding failure.
	closing := s.reset.Load() || (s.connection != nil && s.connection.Load())
	if errors.Is(err, syscall.EPIPE) || (closing && errors.Is(err, io.EOF)) {
		err = net.ErrClosed
	}
	return n, err
}
