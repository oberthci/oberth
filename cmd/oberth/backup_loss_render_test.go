package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/secretstore"
)

func TestBackupSnapshotLossHasNoInvalidResponse(t *testing.T) {
	t.Parallel()
	for _, caller := range []string{"operator", "account"} {
		for _, scenario := range []struct {
			name, reason string
			cause        error
		}{
			{"reset", "Store connection lost", fmt.Errorf("private-reset: %w", syscall.ECONNRESET)},
			{"deadline", "Backup deadline expired", context.DeadlineExceeded},
		} {
			t.Run(caller+"/"+scenario.name, func(t *testing.T) {
				t.Parallel()
				f := newAccountBackupFixture(t)
				transfers := serveInterruptedBackupSnapshot(t, f, scenario.cause)
				archive, err := runFixtureBackup(t, f, caller)
				if err == nil || archive.SHA256 != "" || *transfers != 1 || !errors.Is(err, scenario.cause) {
					t.Fatal("interrupted backup lost its cause, retried or claimed publication", archive, err, *transfers)
				}
				assertRenderedSnapshotLoss(t, err, scenario.reason)
				f.unchanged(t)
				var diagnostic bytes.Buffer
				if code := (application{diagnostic: &diagnostic}).failed(installationFailure(err)); code != 1 {
					t.Fatal("wrong failure exit", code)
				}
				t.Logf("complete diagnostic:\n%s", diagnostic.String())
				if strings.Contains(diagnostic.String(), "invalid response") {
					t.Fatal("transport interruption was also reported as an invalid response")
				}
			})
		}
	}
}

func assertRenderedSnapshotLoss(t *testing.T, err error, reason string) {
	t.Helper()
	refusal := errorRefusal(installationFailure(err))
	text := strings.Join(refusal.Context, "\n")
	const remedy = "Check the store Pod and port-forward, then rerun the backup."
	if !strings.Contains(text, reason) || !strings.Contains(text, remedy) || strings.Contains(text, "private-reset") {
		t.Fatal("operator lost the bounded store cause", refusal)
	}
	var store *publicerr.Error
	if !errors.As(err, &store) || store.Reason() != reason || publicerr.CheckMessage(store.Reason(), 40) != nil || publicerr.CheckMessage(store.Remedy(), 120) != nil {
		t.Fatal("store reason or remedy was replaced", err)
	}
	var diagnostic bytes.Buffer
	if code := (application{diagnostic: &diagnostic}).failed(installationFailure(err)); code != 1 || !strings.Contains(diagnostic.String(), reason) {
		t.Fatal("CLI did not render the store failure", code, diagnostic.String())
	}
}

func serveInterruptedBackupSnapshot(t *testing.T, f accountBackupFixture, cause error) *int {
	t.Helper()
	backend := configureRestoreSnapshot(t, f.source)
	transfers := 0
	open := func(context.Context, secretstore.Config) (*secretstore.Client, func(), error) {
		client, err := secretstore.New(secretstore.Connection{URL: "https://store.test", Transport: testTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/v1/sys/storage/raft/snapshot" {
				transfers++
				prefix := bytes.NewReader(backend.Snapshot[:len(backend.Snapshot)/2])
				body := io.NopCloser(io.MultiReader(prefix, failedSnapshotRead{cause}))
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: body, Request: r}, nil
			}
			return backend.RoundTrip(r)
		})})
		return client, func() {}, err
	}
	f.source.engine.OpenStore, f.engine.OpenStore = open, open
	return &transfers
}

type failedSnapshotRead struct{ cause error }

func (r failedSnapshotRead) Read([]byte) (int, error) { return 0, r.cause }
