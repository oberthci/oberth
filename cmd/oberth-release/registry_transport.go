package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

const registryResponseLimit = 1 << 20

// Bound each exchange, including the SDK's bearer refresh, not the whole push.
// Blob uploads get their own budget; response headers and bodies stay bounded.
func newRegistryTransport(base http.RoundTripper) http.RoundTripper {
	if transport, ok := base.(*http.Transport); ok {
		clone := transport.Clone()
		clone.ResponseHeaderTimeout = 30 * time.Second
		base = clone
	}
	return registryTransport{base: base, control: 30 * time.Second, upload: 15 * time.Minute}
}

type registryTransport struct {
	base            http.RoundTripper
	control, upload time.Duration
}

func (t registryTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	budget := t.control
	if request.Method == http.MethodPatch {
		budget = t.upload
	}
	ctx, cancel := context.WithTimeout(request.Context(), budget)
	response, err := t.base.RoundTrip(request.Clone(ctx))
	if err != nil {
		cancel()
		return nil, registryDenied
	}
	if request.Method != http.MethodHead && response.ContentLength > registryResponseLimit {
		_ = response.Body.Close()
		cancel()
		return nil, registryDenied
	}
	body := &registryResponseBody{body: response.Body, cancel: cancel}
	body.reader = io.LimitedReader{R: response.Body, N: registryResponseLimit + 1}
	body.timer = time.AfterFunc(t.control, body.finish)
	response.Body = body
	return response, nil
}

type registryResponseBody struct {
	body   io.ReadCloser
	reader io.LimitedReader
	cancel context.CancelFunc
	timer  *time.Timer
	once   sync.Once
}

func (b *registryResponseBody) Read(p []byte) (int, error) {
	n, err := b.reader.Read(p)
	if b.reader.N == 0 {
		b.finish()
		return 0, registryDenied
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, registryDenied
	}
	return n, err
}
func (b *registryResponseBody) finish() {
	b.once.Do(func() { b.cancel(); _ = b.body.Close() })
}
func (b *registryResponseBody) Close() error {
	b.timer.Stop()
	b.finish()
	return nil
}
