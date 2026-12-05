package secretstore

import (
	"context"
	"errors"
	"net"
	"syscall"
	"time"
)

func storeDialer(retry bool, lookup func(context.Context, string) ([]net.IPAddr, error)) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	if !retry {
		return dialer.DialContext
	}
	dialer.Timeout = time.Second
	return resolveConnect(dialer.DialContext, lookup)
}

// DNS uses the caller's window. Only TCP establishment uses the one-second
// attempt bound and ten-second retry window; addresses stay fixed for retries.
func resolveConnect(dial func(context.Context, string, string) (net.Conn, error), lookup func(context.Context, string) ([]net.IPAddr, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := lookup(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return retryConnect(func(ctx context.Context, network, _ string) (net.Conn, error) {
			var last error
			for _, ip := range ips {
				conn, err := dial(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				last = err
			}
			return nil, last
		})(ctx, network, address)
	}
}

// A fresh Pod may precede its network policy admission. Retry only connection
// establishment, before credentials or an HTTP request have been sent.
func retryConnect(dial func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		attempts, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		for {
			conn, err := dial(attempts, network, address)
			if err == nil || !retryableConnect(err) {
				return conn, err
			}
			if attempts.Err() != nil {
				return nil, connectDeadline(ctx)
			}
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-attempts.Done():
				timer.Stop()
				return nil, connectDeadline(ctx)
			case <-timer.C:
			}
		}
	}
}

func retryableConnect(err error) bool {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return false
	}
	var failure net.Error
	return errors.Is(err, syscall.ECONNREFUSED) || errors.As(err, &failure) && failure.Timeout()
}

// Exhausting the connection window is a connection timeout, not the caller's
// snapshot deadline. Preserve cancellation only when the caller actually ended.
func connectDeadline(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return syscall.ETIMEDOUT
}
