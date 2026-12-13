package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
)

func TestReconnectKeepsJSONAndExitCodes(t *testing.T) {
	for mode, want := range map[string]int{"recovers": 0, "exhausts": 1, "cancel": 130} {
		t.Run(mode, func(t *testing.T) { checkReconnectCLI(t, mode, want) })
	}
}
func checkReconnectCLI(t *testing.T, mode string, want int) {
	t.Helper()

	app, out, diagnostic := fixture(t, fake.Bindings())
	clock := fake.NewClock()
	app.config.Now = clock.Now
	base := app.config.Transport
	calls := 0
	app.config.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if mode == "recovers" && calls == 4 {
			return base.RoundTrip(r)
		}
		return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	})
	app.config.Wait = func(_ context.Context, d time.Duration) error {
		if mode == "cancel" {
			return context.Canceled
		}
		clock.Advance(d)
		return nil
	}
	code := app.run(t.Context(), []string{"repo", "list", "--json"})
	if code != want {
		t.Fatal(code, want, diagnostic.String())
	}
	if mode == "recovers" {
		if !json.Valid(out.Bytes()) {
			t.Fatal("JSON polluted", out.String())
		}
	} else if out.Len() != 0 {
		t.Fatal("failed JSON output changed", out.String())
	}
	count := strings.Count(diagnostic.String(), "Server is not answering; trying again for up to 75 s.")
	if mode != "cancel" && count != 1 || mode == "cancel" && count != 0 {
		t.Fatal("notice missing, repeated, or premature", diagnostic.String())
	}
}

func TestReconnectLiveHoldCheckNeverWaits(t *testing.T) {
	remote, err := client.New(client.Config{Options: client.Options{URL: "https://listener.invalid"}, Transport: testTransport(func(*http.Request) (*http.Response, error) {
		return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	}), Wait: func(context.Context, time.Duration) error {
		t.Fatal("maintenance acquired a second retry window")
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	if _, err = readLiveHolds(t.Context(), remote, 0); err == nil {
		t.Fatal("unreachable hold check succeeded")
	}
}

func TestReconnectSecretPutKeepsForegroundRetryAndDiagnostic(t *testing.T) {
	for _, stage := range []string{"grant", "write"} {
		t.Run(stage, func(t *testing.T) { checkReconnectSecretPut(t, stage) })
	}
}
func checkReconnectSecretPut(t *testing.T, stage string) {
	t.Helper()
	bindings := fake.Bindings()
	writes := 0
	bindings.SecretPut.Handler = apicontract.HandlerFunc[apicontract.SecretPutArgs, apicontract.Receipt](func(ctx context.Context, _ apicontract.Caller, q apicontract.SecretPutArgs) (apicontract.Call[apicontract.Receipt], error) {
		value, ok := apicontract.SecretValue(ctx)
		if !ok || string(value) != "private-fixture" {
			t.Fatal("private value changed")
		}
		return func(context.Context) (apicontract.Receipt, error) {
			writes++
			return apicontract.Receipt{ID: q.Secret, State: "stored"}, nil
		}, nil
	})
	app, out, diagnostic := fixture(t, bindings)
	app.in = strings.NewReader("private-fixture")
	clock := fake.NewClock()
	app.config.Now = clock.Now
	app.config.Wait = func(_ context.Context, d time.Duration) error { clock.Advance(d); return nil }
	base := app.config.Transport
	attempts := 0
	app.config.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		write := r.URL.Path == "/api/secrets/put"
		if write == (stage == "write") {
			attempts++
			if attempts < 4 {
				return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
			}
		}
		return base.RoundTrip(r)
	})
	code := app.run(t.Context(), []string{"secret", "put", "registry/key", "--repo", "origin/team/widget", "--file", ".oberth/build.yaml", "--step", "build"})
	if code != 0 || attempts != 4 || writes != 1 {
		t.Fatal("foreground grant/write did not reconnect once", code, attempts, writes, diagnostic.String())
	}
	if diagnostic.String() != "Server is not answering; trying again for up to 75 s.\n" || strings.Contains(out.String(), "private-fixture") {
		t.Fatal("secret diagnostic missing or private bytes printed", diagnostic.String())
	}
}
