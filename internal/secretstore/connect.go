package secretstore

import (
	"context"
	"errors"
	"net"
	"syscall"
	"time"
)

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
