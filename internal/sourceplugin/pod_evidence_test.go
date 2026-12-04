package sourceplugin

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcedelivery"
)

func TestPodEvidenceClientRequiresDurableAcknowledgement(t *testing.T) {
	for _, status := range []int{204, 200, 401, 403, 502, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			calls := 0
			client := ruleLoadClient(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != sourcedelivery.PodEvidencePath || r.Method != http.MethodPost || r.Header.Get("Authorization") == "" {
					t.Fatal("unbound registration", r.URL, r.Method)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil || len(body) != 0 {
					t.Fatal("client sent selectors", string(body), err)
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
			})
			client.endpoint += sourcedelivery.LoadPath
			client.wait = func(context.Context, time.Duration) error { return context.Canceled }
			err := client.RegisterPod(t.Context())
			if (err == nil) != (status == 204) || calls != 1 {
				t.Fatal("incorrect registration acknowledgement", err, calls)
			}
		})
	}
}

func TestInitRecordsHoldPodDeadline(t *testing.T) {
	t.Setenv("OBERTH_ASSIST_STATE", "1")
	root := t.TempDir()
	deadline := "2026-12-04T06:03:00Z"
	response := &http.Response{Header: http.Header{}}
	response.Header.Set(sourcedelivery.PodDeadlineHeader, deadline)
	if err := saveHoldDeadline(root, response); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, assistpatch.HoldDeadlineFile)
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != deadline {
		t.Fatal("helper lacks native deadline", string(raw), err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0444 {
		t.Fatal("deadline unreadable to authored main UID", info, err)
	}
}

func TestInitRejectsInvalidHoldPodDeadline(t *testing.T) {
	t.Setenv("OBERTH_ASSIST_STATE", "1")
	for _, kind := range []string{"source", "pod"} {
		t.Run(kind, func(t *testing.T) {
			client := ruleLoadClient(t, func(*http.Request) (*http.Response, error) {
				response := ruleArchiveResponse(t)
				if kind == "pod" {
					response.StatusCode = http.StatusNoContent
					response.Body = io.NopCloser(strings.NewReader(""))
				}
				response.Header.Set(sourcedelivery.PodDeadlineHeader, "invalid")
				return response, nil
			})
			var err error
			if kind == "source" {
				err = client.Load(t.Context(), ruleArtifact(), filepath.Join(t.TempDir(), "source.tgz"))
			} else {
				err = client.RegisterPod(t.Context())
			}
			if err == nil {
				t.Fatal("invalid native deadline accepted")
			}
		})
	}
}
