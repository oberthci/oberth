package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

// A real SQLite snapshot crosses the asynchronous pipe, HTTP error encoder and
// client decoder. Lower the producer's configured default, not the fixture size.
func TestBackupSizeRefusalAndRaisedBoundRoundTrip(t *testing.T) {
	t.Parallel()
	clock := fake.NewClock()
	db, err := openDefaultFixtureStore(t, filepath.Join(t.TempDir(), "state.db"), store.DefaultOptions(clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	configured := int64(1)
	options := stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema}
	streams := &fake.Streams{Archive: func(ctx context.Context, _ apicontract.Caller, q apicontract.DatabaseBackupArgs) (io.ReadCloser, error) {
		request := options
		request.MaxBytes = configured
		if q.MaxDatabaseBytes != 0 {
			request.MaxBytes = q.MaxDatabaseBytes
		}
		reader, writer := io.Pipe()
		go func() { _, e := db.Snapshot(ctx, request, writer); _ = writer.CloseWithError(e) }()
		return reader, nil
	}}
	transport := backupLimitTestTransport(t, streams)
	remote, err := client.New(client.Config{Options: client.Options{URL: "https://server.test"}, Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	stream, err := remote.DatabaseBackup(t.Context(), 0, false)
	if stream != nil || err == nil {
		t.Fatal("default bound did not refuse before streaming", err)
	}
	checkBackupSizeRefusal(t, err)
	const raised = 2 << 20
	stream, err = remote.DatabaseBackup(t.Context(), raised, false)
	if err != nil {
		t.Fatal("raised backup bound failed", err)
	}
	archive, err := io.ReadAll(stream)
	_ = stream.Close()
	if err != nil {
		t.Fatal(err)
	}
	options.MaxBytes = raised
	backup, err := store.NewBackup(filepath.Join(t.TempDir(), "inspect.db"))
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "restored.db")
	if _, err = backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: destination}, bytes.NewReader(archive)); err != nil {
		t.Fatal("matching restore bound failed", err)
	}
	// An omitted request override also accepts a raised installation configuration.
	configured = raised
	stream, err = remote.DatabaseBackup(t.Context(), 0, false)
	if err != nil {
		t.Fatal("configured raised bound failed", err)
	}
	_, err = io.Copy(io.Discard, stream)
	_ = stream.Close()
	if err != nil {
		t.Fatal(err)
	}
}

func checkBackupSizeRefusal(t *testing.T, err error) {
	t.Helper()
	refusal := publicerr.Classify(err)
	if refusal.Code() != publicerr.DatabaseTooLarge || refusal.Reason() != "database over backup limit" || len(refusal.Reason()) > 40 {
		t.Fatal("size refusal mapping changed", err)
	}
	text := err.Error()
	for _, want := range []string{"database ", " bytes, limit 1;", "--max-database-bytes", "backup.max_database_bytes"} {
		if !strings.Contains(text, want) {
			t.Fatalf("refusal lost %q: %v", want, err)
		}
	}
	if strings.Contains(text, "damaged") || strings.Contains(text, "inconsistent") {
		t.Fatal("false damage diagnosis", text)
	}
}

type backupLimitTransport struct {
	handler http.Handler
	t       *testing.T
}

func (s backupLimitTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Header.Set("Authorization", "Bearer valid")
	w := &backupLimitWriter{httptest.NewRecorder()}
	s.handler.ServeHTTP(w, r)
	response := w.Result()
	if response.StatusCode != 200 && response.StatusCode != 400 {
		s.t.Logf("backup fixture reply: HTTP %d: %s", response.StatusCode, w.Body.String())
		return nil, fmt.Errorf("unexpected HTTP status %d", response.StatusCode)
	}
	return response, nil
}

// Support the stream transport's write deadlines while retaining its HTTP reply.
type backupLimitWriter struct{ *httptest.ResponseRecorder }

func (*backupLimitWriter) SetWriteDeadline(time.Time) error { return nil }
func (w *backupLimitWriter) FlushError() error              { w.Flush(); return nil }

func backupLimitTestTransport(t *testing.T, streams *fake.Streams) backupLimitTransport {
	t.Helper()
	c := testComposition(t)
	c.api.BeginDrain()
	c.streams = streams
	if err := newTransport(t.Context(), c, io.Discard); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.api.BeginDrain)
	return backupLimitTransport{handler: c.api.Handler(), t: t}
}
