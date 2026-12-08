package sourceplugin

import (
	"context"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReleasedSourceConfigurationUsesTerminal501(t *testing.T) {
	server := sourcedelivery.New(sourcedelivery.Config{})
	calls, waits := 0, 0
	client := ruleLoadClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		if w.Code != 501 {
			t.Fatalf("configuration status=%d", w.Code)
		}
		return w.Result(), nil
	})
	client.endpoint = "https://source.invalid" + sourcedelivery.LoadPath
	client.wait = func(context.Context, time.Duration) error { waits++; return context.Canceled }
	err := client.Load(t.Context(), ruleArtifact(), filepath.Join(t.TempDir(), "source.tgz"))
	if calls != 1 || waits != 0 || err == nil || err.Error() != failure(reasonDisabled).Error() {
		t.Fatalf("configuration retried: calls=%d waits=%d err=%v", calls, waits, err)
	}
}

func TestReleasedSource503HasNoConfigurationSubtype(t *testing.T) {
	response := &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(`{"code":"configuration"}`))}
	if err := responseFailure(response); err.Error() != failure(reasonTransfer).Error() {
		t.Fatal("new configuration protocol retained", err)
	}
}
