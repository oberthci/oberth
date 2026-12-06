package client

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/strictjson"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDatabaseBackupUsesIndependentRouteAndDoesNotRetry(t *testing.T) {
	for _, status := range []int{200, 403, 503, 302} {
		calls := 0
		c := testClient(t, roundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			body, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || r.URL.Path != "/api/admin/database-backup" || string(body) != "{}" || r.Header.Get("Content-Type") != "application/json" {
				t.Fatal("incorrect backup request", r.URL, string(body))
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/octet-stream"}}, Body: io.NopCloser(strings.NewReader("canonical archive"))}, nil
		}), nil)
		stream, err := c.DatabaseBackup(t.Context(), 0, false)
		if calls != 1 || (err == nil) != (status == 200) {
			t.Fatal("backup response or retry", status, calls, err)
		}
		if stream != nil {
			body, readErr := io.ReadAll(stream)
			_ = stream.Close()
			if readErr != nil || string(body) != "canonical archive" {
				t.Fatal("archive stream changed", string(body), readErr)
			}
		}
	}
}

func TestDatabaseBackupExplainsOldStrictServer(t *testing.T) {
	for _, limit := range []int64{0, 2 << 30} {
		for _, status := range []int{http.StatusBadRequest, http.StatusServiceUnavailable} {
			calls := 0
			c := testClient(t, roundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				body := oldStrictBackupReply(t, r, limit)
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
			}), nil)
			stream, err := c.DatabaseBackup(t.Context(), limit, false)
			if stream != nil || err == nil || calls != 1 {
				t.Fatal("old server response was retried or accepted", calls, err)
			}
			checkOldBackupLimitRefusal(t, err, status == http.StatusBadRequest && limit != 0)
		}
	}
}

func oldStrictBackupReply(t *testing.T, r *http.Request, limit int64) []byte {
	t.Helper()
	// Match the old admin route's strict decoder and public error serialization.
	var args struct{}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	err = strictjson.DecodeStrictObject(body, &args, 4096)
	if (err != nil) != (limit != 0) {
		t.Fatal("old server accepted the new field", err)
	}
	if err == nil {
		err = publicerr.New(publicerr.InvalidInput, "Unsupported request media type.", "Use application/json.", nil)
	}
	body, err = json.Marshal(publicerr.Classify(err))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestDatabaseBackupLimitDoesNotRelabelOtherRefusals(t *testing.T) {
	var args struct{}
	unknown := strictjson.DecodeStrictObject([]byte(`{"max_database_bytes":1}`), &args, 4096)
	otherField := strictjson.DecodeStrictObject([]byte(`{"other":1}`), &args, 4096)
	media := publicerr.New(publicerr.InvalidInput, "Unsupported request media type.", "Use application/json.", nil)
	for _, tc := range []struct {
		err   error
		limit int64
	}{
		{unknown, 0},
		{otherField, 1},
		{media, 1},
	} {
		body, err := json.Marshal(publicerr.Classify(tc.err))
		if err != nil {
			t.Fatal(err)
		}
		err = DatabaseBackupRefusal(body, http.StatusBadRequest, tc.limit, false)
		checkOldBackupLimitRefusal(t, err, false)
		got, want := publicerr.Classify(err), publicerr.Classify(tc.err)
		if got.Code() != want.Code() || got.Reason() != want.Reason() || got.Detail != want.Detail || got.Remedy() != want.Remedy() {
			t.Fatal("unrelated refusal changed", got, want)
		}
	}
}

func checkOldBackupLimitRefusal(t *testing.T, err error, compatibility bool) {
	t.Helper()

	refusal := publicerr.Classify(err)
	if (refusal.Reason() == "server too old for backup limit") != compatibility {
		t.Fatal("wrong compatibility diagnosis", compatibility, err)
	}
	if compatibility && (len(refusal.Reason()) > 40 || refusal.Detail != "copy the stopped database volume, then upgrade with --no-backup" || refusal.Remedy() != refusal.Detail || refusal.ID != "backup-limit-unsupported") {
		t.Fatal("missing recovery detail", err)
	}
}

func TestDatabaseBackupExplainsUnsupportedHistory(t *testing.T) {
	for _, tc := range []struct {
		name             string
		generic, history bool
		status           int
	}{
		{"unknown-field", false, true, http.StatusBadRequest},
		{"generic-input", true, true, http.StatusBadRequest},
		{"other-status", false, true, http.StatusServiceUnavailable},
		{"generic-other-status", true, true, http.StatusServiceUnavailable},
		{"no-history", false, false, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := testClient(t, roundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				body := oldHistoryBackupReply(t, r, tc.history, tc.generic)
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
			}), nil)
			stream, err := c.DatabaseBackup(t.Context(), 1024, tc.history)
			if stream != nil || err == nil || calls != 1 {
				t.Fatal("old server response was retried or accepted", calls, err)
			}
			refusal := publicerr.Classify(err)
			want := tc.history && tc.status == http.StatusBadRequest
			if (refusal.Reason() == "Server does not know --with-history.") != want {
				t.Fatal("wrong history compatibility diagnosis", err)
			}
			if want && (len(refusal.Reason()) > 40 || refusal.Detail == "" || refusal.Detail != refusal.Remedy()) {
				t.Fatal("missing separate recovery detail", err)
			}
		})
	}
}

func oldHistoryBackupReply(t *testing.T, r *http.Request, history, generic bool) []byte {
	t.Helper()
	// The previous server supports limits but not with_history.
	var args struct {
		MaxDatabaseBytes int64 `json:"max_database_bytes,omitempty"`
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	err = strictjson.DecodeStrictObject(body, &args, 4096)
	if (err != nil) != history || !history && args.MaxDatabaseBytes != 1024 {
		t.Fatal("old server scope decoding changed", args, err)
	}
	if err == nil {
		err = publicerr.New(publicerr.InvalidInput, "Unsupported request media type.", "Use application/json.", nil)
	} else if generic {
		err = publicerr.New(publicerr.InvalidInput, "Invalid request arguments.", "Check the request.", nil)
	}
	body, err = json.Marshal(publicerr.Classify(err))
	if err != nil {
		t.Fatal(err)
	}
	return body
}
