package secretstore

import (
	"context"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestConnectSlowDNSThenTLSSuccess(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	// This test is sequential: parallel package tests wait until it returns.
	original := net.DefaultResolver
	net.DefaultResolver = slowStoreResolver(t)
	defer func() { net.DefaultResolver = original }()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	client, err := New(Connection{URL: "https://store.test:" + port, ServerName: "example.com", CA: ca, RetryConnect: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	status, err := client.JSON(t.Context(), Request{Method: "POST", Path: "/auth/kubernetes/login"}, nil)
	if err != nil || status != http.StatusNoContent {
		t.Fatal(status, err)
	}
}

func slowStoreResolver(t *testing.T) *net.Resolver {
	t.Helper()
	var workers sync.WaitGroup
	t.Cleanup(workers.Wait)
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		client, server := net.Pipe()
		workers.Go(func() { serveSlowStoreDNS(t, ctx, server) })
		return client, nil
	}}
}

func serveSlowStoreDNS(t *testing.T, ctx context.Context, server net.Conn) {
	defer server.Close()
	var size uint16
	if err := binary.Read(server, binary.BigEndian, &size); err != nil {
		return
	}
	packet := make([]byte, size)
	if _, err := io.ReadFull(server, packet); err != nil {
		return
	}
	var message dnsmessage.Message
	if err := message.Unpack(packet); err != nil {
		t.Error(err)
		return
	}
	select {
	case <-time.After(1500 * time.Millisecond):
	case <-ctx.Done():
		return
	}
	message.Response, message.RecursionAvailable = true, true
	message.Additionals = nil
	for _, question := range message.Questions {
		if question.Type == dnsmessage.TypeA {
			message.Answers = append(message.Answers, dnsmessage.Resource{
				Header: dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET, Type: dnsmessage.TypeA},
				Body:   &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}},
			})
		}
	}
	packet, err := message.Pack()
	if err != nil {
		t.Error(err)
		return
	}
	if err = binary.Write(server, binary.BigEndian, uint16(len(packet))); err == nil {
		_, _ = server.Write(packet)
	}
}

func TestConnectDNSUsesCallerWindowBeforeTCPRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := net.Pipe()
		defer first.Close()
		defer second.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		lookups, attempts := 0, 0
		started := time.Now() //nolint:forbidigo // synctest owns the clock.
		dial := resolveConnect(func(_ context.Context, network, address string) (net.Conn, error) {
			attempts++
			if network != "tcp" || address != "[::1]:8200" {
				t.Fatal("TCP dial did not receive resolved address", network, address)
			}
			if attempts < 3 {
				return nil, syscall.ECONNREFUSED
			}
			return first, nil
		}, func(ctx context.Context, host string) ([]net.IPAddr, error) {
			lookups++
			if host != "store.test" {
				t.Fatal(host)
			}
			select {
			case <-time.After(12 * time.Second):
				return []net.IPAddr{{IP: net.IPv6loopback}}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
		conn, err := dial(ctx, "tcp", "store.test:8200")
		if err != nil || conn != first || lookups != 1 || attempts != 3 || connectElapsed(started) != 12400*time.Millisecond {
			t.Fatal(conn, err, lookups, attempts, connectElapsed(started))
		}
	})
}

func TestConnectDNSErrorIsNotRetried(t *testing.T) {
	for _, failure := range []error{&net.DNSError{IsTimeout: true}, &net.DNSError{IsNotFound: true}} {
		lookups, attempts := 0, 0
		dial := resolveConnect(func(context.Context, string, string) (net.Conn, error) {
			attempts++
			return nil, syscall.ECONNREFUSED
		}, func(context.Context, string) ([]net.IPAddr, error) {
			lookups++
			return nil, failure
		})
		_, err := dial(t.Context(), "tcp", "store.test:8200")
		if !errors.Is(err, failure) || lookups != 1 || attempts != 0 {
			t.Fatal(err, lookups, attempts)
		}
	}
}

func TestConnectDNSHonorsCallerCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		dial := storeDialer(true, func(ctx context.Context, _ string) ([]net.IPAddr, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
		started := time.Now() //nolint:forbidigo // synctest owns the clock.
		_, err := dial(ctx, "tcp", "store.test:8200")
		if !errors.Is(err, context.DeadlineExceeded) || connectElapsed(started) != 2*time.Second {
			t.Fatal(err, connectElapsed(started))
		}
	})
}

func TestConnectTriesResolvedAddresses(t *testing.T) {
	first, second := net.Pipe()
	defer first.Close()
	defer second.Close()
	attempts := 0
	dial := resolveConnect(func(_ context.Context, _, address string) (net.Conn, error) {
		attempts++
		if address == "[fe80::1%test]:8200" {
			return nil, syscall.ECONNREFUSED
		}
		if address != "127.0.0.1:8200" {
			t.Fatal(address)
		}
		return first, nil
	}, func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("fe80::1"), Zone: "test"}, {IP: net.IPv4(127, 0, 0, 1)}}, nil
	})
	conn, err := dial(t.Context(), "tcp", "store.test:8200")
	if err != nil || conn != first || attempts != 2 {
		t.Fatal(conn, err, attempts)
	}
}
