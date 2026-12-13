package secretstore

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestBrokerReconnectUsesOneBoundForAllSecrets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		started := time.Now() //nolint:forbidigo // synctest owns the clock.
		c, err := New(Connection{URL: "https://broker.invalid", Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			calls++
			if time.Since(started) < 105*time.Second { //nolint:forbidigo // synctest owns the clock.
				return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"value":"Zml4dHVyZQ=="}`))}, nil
		})})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		values, err := c.fetchBroker(t.Context(), []byte("fixture"), []string{"one/value", "two/value"})
		if err != nil || len(values) != 2 || calls < 3 {
			t.Fatal(calls, len(values), err)
		}
	})
}

func TestBrokerReconnectExpiresAndCancels(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(map[bool]string{false: "bound", true: "cancel"}[stop], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { brokerReconnectBound(t, stop) })
		})
	}
}

func TestBrokerReconnectNeverReplaysSentOrPermanentFailures(t *testing.T) {
	for _, cause := range []error{io.EOF, &net.OpError{Op: "read", Err: syscall.ECONNRESET}, &net.DNSError{IsNotFound: true}, &net.OpError{Op: "dial", Err: syscall.EACCES}, &net.OpError{Op: "dial", Err: errors.Join(syscall.ECONNREFUSED, syscall.EACCES)}, errors.Join(&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, syscall.ECONNREFUSED)} {
		calls := 0
		c, err := New(Connection{URL: "https://broker.invalid", Transport: roundTrip(func(*http.Request) (*http.Response, error) { calls++; return nil, cause })})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.fetchBroker(t.Context(), []byte("fixture"), []string{"one/value"})
		c.Close()
		if err == nil || calls != 1 {
			t.Fatal(cause, calls, err)
		}
	}
}

func brokerReconnectBound(t *testing.T, stop bool) {
	t.Helper()
	calls := 0
	c, err := New(Connection{URL: "https://broker.invalid", Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	})})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if stop {
		time.AfterFunc(2*time.Second, cancel)
	}
	started := time.Now() //nolint:forbidigo // synctest owns the clock.
	values, err := c.fetchBroker(ctx, []byte("fixture"), []string{"one/value"})
	want := 120 * time.Second
	if stop {
		want = 2 * time.Second
	}
	elapsed := time.Since(started) //nolint:forbidigo // synctest owns the clock.
	if values != nil || err == nil || elapsed != want || calls > 63 {
		t.Fatal(calls, elapsed, err)
	}
	if stop && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestBrokerReconnectSharesDeadlineAcrossPaths(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now() //nolint:forbidigo // synctest owns the clock.
		delivered := false
		c, err := New(Connection{URL: "https://broker.invalid", Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			if !delivered && time.Since(started) >= 60*time.Second { //nolint:forbidigo // synctest owns the clock.
				delivered = true
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"value":"Zml4dHVyZQ=="}`))}, nil
			}
			return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
		})})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		values, err := c.fetchBroker(t.Context(), []byte("fixture"), []string{"one/value", "two/value"})
		elapsed := time.Since(started) //nolint:forbidigo // synctest owns the clock.
		if !delivered || values != nil || err == nil || elapsed != 120*time.Second {
			t.Fatal("per-path retries renewed delivery deadline or returned partial secrets", delivered, elapsed, err)
		}
	})
}

func TestBrokerReconnectDeliversBeforeStartingStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now() //nolint:forbidigo // synctest owns the clock.
		c, err := New(Connection{URL: "https://broker.invalid", Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			if time.Since(started) < 52*time.Second { //nolint:forbidigo // synctest owns the clock.
				return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"value":"Zml4dHVyZQ=="}`))}, nil
		})})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		launched := 0
		var directory string
		delivery := Delivery{Parent: t.TempDir(), Token: []byte("fixture"), Paths: []string{"registry/key"}, Run: func(_ context.Context, dir string) error {
			launched++
			directory = dir
			value, err := os.ReadFile(filepath.Join(dir, "registry/key"))
			if err != nil || string(value) != "fixture" {
				t.Fatal("step started without its secret", err)
			}
			return nil
		}}
		err = deliver(t.Context(), delivery, func(string) error { return nil }, func(ctx context.Context) (map[string][]byte, error) {
			return c.fetchBroker(ctx, delivery.Token, delivery.Paths)
		})
		if err != nil || launched != 1 {
			t.Fatal("upgrade failed the step before command launch", launched, err)
		}
		if _, err = os.Stat(directory); !os.IsNotExist(err) {
			t.Fatal("private delivery retained after step", err)
		}
	})
}

func TestBrokerReconnectAnnouncesOnlyPendingRefusals(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run(map[bool]string{false: "quick", true: "waiting"}[pending], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkBrokerReconnectNotice(t, pending)
			})
		})
	}
}

func checkBrokerReconnectNotice(t *testing.T, pending bool) {
	t.Helper()
	var diagnostic bytes.Buffer
	calls := 0
	c, err := New(Connection{URL: "https://broker.invalid", Diagnostic: &diagnostic, Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		limit := 2
		if pending {
			limit = 4
		}
		if calls < limit {
			return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"value":"Zml4dHVyZQ=="}`))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, err = c.fetchBroker(t.Context(), []byte("fixture"), []string{"one/value", "two/value"})
	want := ""
	if pending {
		want = "Server is not answering; trying again for up to 120 s.\n"
	}
	if err != nil || diagnostic.String() != want {
		t.Fatalf("notice=%q err=%v", diagnostic.String(), err)
	}
}
