package client

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/publicerr"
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
		stream, err := c.DatabaseBackup(t.Context(), 0)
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
				// Match the old server's strict decoder, which only accepted {}.
				var args struct{}
				decoder := json.NewDecoder(r.Body)
				decoder.DisallowUnknownFields()
				err := decoder.Decode(&args)
				if (err != nil) != (limit != 0) {
					t.Fatal("old server accepted the new field", err)
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"code":"invalid_input","reason":"Invalid request arguments.","remedy":"Use the declared fields and limits for this operation."}`))}, nil
			}), nil)
			stream, err := c.DatabaseBackup(t.Context(), limit)
			if stream != nil || err == nil || calls != 1 {
				t.Fatal("old server response was retried or accepted", calls, err)
			}
			checkOldBackupLimitRefusal(t, err, status == http.StatusBadRequest && limit != 0)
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
