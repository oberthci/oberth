package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"syscall"
	"testing"

	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/client-go/tools/portforward"
)

// The real client-go copier reports the reset after its successful peer closes.
func resetLibraryStream(ctx context.Context, t *testing.T, fail bool) error {
	t.Helper()
	stream := &libraryResetStream{fail: fail, started: make(chan struct{}), finish: make(chan struct{}), reset: make(chan struct{}), copied: make(chan struct{})}
	connection := &libraryStreamConnection{data: stream, closed: make(chan bool)}
	stop, ready := make(chan struct{}), make(chan struct{})
	forward, err := portforward.NewOnAddresses(libraryStreamDialer{connection}, []string{"127.0.0.1"}, []string{"0:8200"}, stop, ready, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- forward.ForwardPorts() }()
	<-ready
	ports, err := forward.GetPorts()
	if err != nil || len(ports) != 1 {
		t.Fatal("forwarding port missing", err)
	}
	local, err := (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:"+strconv.Itoa(int(ports[0].Local)))
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	if _, err = local.Write([]byte("completed operation")); err != nil {
		t.Fatal(err)
	}
	<-stream.started
	close(stream.finish)
	<-stream.copied // HandleError ran before the copy goroutine closed its stream.
	close(stop)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if fail {
		return io.ErrUnexpectedEOF
	}
	return nil
}

type libraryStreamDialer struct{ connection httpstream.Connection }

func (d libraryStreamDialer) Dial(...string) (httpstream.Connection, string, error) {
	return d.connection, portforward.PortForwardProtocolV1Name, nil
}

type libraryStreamConnection struct {
	httpstream.Connection
	data   *libraryResetStream
	closed chan bool
	once   sync.Once
}

func (c *libraryStreamConnection) CreateStream(headers http.Header) (httpstream.Stream, error) {
	if headers.Get("streamType") == "data" {
		return c.data, nil
	}
	return libraryErrorStream{}, nil
}
func (c *libraryStreamConnection) CloseChan() <-chan bool { return c.closed }
func (c *libraryStreamConnection) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}
func (*libraryStreamConnection) RemoveStreams(...httpstream.Stream) {}

type libraryErrorStream struct{ httpstream.Stream }

func (libraryErrorStream) Read([]byte) (int, error) { return 0, io.EOF }
func (libraryErrorStream) Close() error             { return nil }

type libraryResetStream struct {
	httpstream.Stream
	fail                           bool
	started, finish, reset, copied chan struct{}
	resetOnce, closeOnce           sync.Once
}

func (s *libraryResetStream) Read([]byte) (int, error) {
	if s.fail {
		<-s.reset
	} else {
		<-s.finish
	}
	return 0, io.EOF
}
func (s *libraryResetStream) Write([]byte) (int, error) {
	close(s.started)
	if s.fail {
		return 0, io.ErrUnexpectedEOF
	}
	<-s.reset
	return 0, syscall.ECONNRESET
}
func (s *libraryResetStream) Reset() error {
	s.resetOnce.Do(func() { close(s.reset) })
	return nil
}
func (s *libraryResetStream) Close() error {
	s.closeOnce.Do(func() { close(s.copied) })
	return nil
}
