package sourceplugin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/utils/clock"
)

type brokenSourceBody struct{ err error }

func (b brokenSourceBody) Read([]byte) (int, error) { return 0, b.err }
func (brokenSourceBody) Close() error               { return nil }

func TestInterruptedSourceBodyRestartsWithinLoad(t *testing.T) {
	for _, cause := range []error{io.ErrUnexpectedEOF, syscall.ECONNRESET, syscall.ETIMEDOUT, os.ErrDeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			calls, waits := 0, 0
			path := filepath.Join(t.TempDir(), "source.tgz")
			identityOK(t, os.WriteFile(path, []byte("existing"), 0600))
			client := ruleLoadClient(t, func(request *http.Request) (*http.Response, error) {
				calls++
				want := "Bearer bound-token"
				if calls == 2 {
					want = "Bearer rotated-token"
				}
				if request.Header.Get("Authorization") != want {
					t.Error("body restart reused a stale token")
				}
				response := ruleArchiveResponse(t)
				if calls == 1 {
					response.Body = io.NopCloser(io.MultiReader(strings.NewReader("partial"), brokenSourceBody{cause}))
				}
				return response, nil
			})
			client.wait = func(context.Context, time.Duration) error {
				identityOK(t, os.WriteFile(client.tokenFile, []byte("rotated-token"), 0600))
				checkUnpublishedArchive(t, path)
				return oneRetryWait(&waits)
			}
			err := client.Load(t.Context(), ruleArtifact(), path)
			body, readErr := os.ReadFile(path)
			if err != nil || readErr != nil || string(body) != "archive" || calls != 2 || waits != 1 {
				t.Fatalf("Load=%v read=%v calls=%d waits=%d destination=%q", err, readErr, calls, waits, body)
			}
		})
	}
}

func checkUnpublishedArchive(t *testing.T, path string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("retry retained partial scratch: %v %v", entries, err)
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != "existing" {
		t.Fatal("retry replaced destination", err)
	}
}

func TestInterruptedBodiesShareBackoffAndStepCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	now := time.Unix(0, 0)
	calls, waits, logs := 0, 0, 0
	client := ruleLoadClient(t, func(*http.Request) (*http.Response, error) {
		calls++
		r := ruleArchiveResponse(t)
		r.Body = brokenSourceBody{io.ErrUnexpectedEOF}
		return r, nil
	})
	client.now = func() time.Time { return now }
	client.jitter = func(ceiling time.Duration) time.Duration {
		want := 2 * time.Second
		if calls == 1 {
			want = time.Second
		}
		if ceiling != want {
			t.Errorf("body retry reset its backoff: %s want %s", ceiling, want)
		}
		return ceiling
	}
	client.log = func(message string) {
		if message != reasonWaiting {
			t.Fatal("waiting log disclosed a dependency error", message)
		}
		logs++
	}
	client.wait = func(_ context.Context, delay time.Duration) error {
		waits++
		now = now.Add(delay)
		if !now.Before(time.Unix(61, 0)) {
			cancel()
		}
		return ctx.Err()
	}
	err := client.Load(ctx, ruleArtifact(), filepath.Join(t.TempDir(), "source.tgz"))
	if err == nil || err.Error() != failure(reasonTransfer).Error() || calls != 31 || waits < calls || logs != 2 {
		t.Fatalf("body cancellation: err=%v requests=%d waits=%d logs=%d", err, calls, waits, logs)
	}
}

func TestSourceCorruptionAndRefusalStayTerminal(t *testing.T) {
	for _, mode := range []string{"digest", "missing receipt", "read failure", "forbidden"} {
		t.Run(mode, func(t *testing.T) {
			calls, waits := 0, 0
			client := ruleLoadClient(t, func(*http.Request) (*http.Response, error) {
				calls++
				r := ruleArchiveResponse(t)
				switch mode {
				case "digest":
					r.Body = io.NopCloser(strings.NewReader("private corrupt bytes"))
				case "missing receipt":
					r.Trailer = nil
				case "read failure":
					r.Body = brokenSourceBody{errors.New("private storage detail")}
				case "forbidden":
					r.StatusCode = http.StatusForbidden
					r.Body = io.NopCloser(strings.NewReader("private refusal detail"))
				}
				return r, nil
			})
			client.wait = func(context.Context, time.Duration) error { waits++; return context.Canceled }
			want := reasonReceipt
			switch mode {
			case "read failure":
				want = reasonTransfer
			case "forbidden":
				want = reasonDenied
			}
			checkTerminalSource(t, client, want)
			if calls != 1 || waits != 0 {
				t.Fatalf("terminal failure retried: calls=%d waits=%d", calls, waits)
			}
		})
	}
}

func checkTerminalSource(t *testing.T, client *Client, want string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.tgz")
	identityOK(t, os.WriteFile(path, []byte("existing"), 0600))
	err := client.Load(t.Context(), ruleArtifact(), path)
	body, readErr := os.ReadFile(path)
	entries, dirErr := os.ReadDir(filepath.Dir(path))
	if err == nil || err.Error() != failure(want).Error() || readErr != nil || string(body) != "existing" || dirErr != nil || len(entries) != 1 {
		t.Fatalf("terminal failure: err=%v read=%v dir=%v", err, readErr, dirErr)
	}
}

// A second interruption and a stalled request share the first recovery deadline.
func TestInterruptedLoadRecoveryDeadline(t *testing.T) {
	for _, budget := range []time.Duration{0, 5 * time.Second} {
		t.Run(budget.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkRecoveryDeadline(t, budget)
			})
		})
	}
}

func checkRecoveryDeadline(t *testing.T, budget time.Duration) {
	t.Helper()
	ctx := t.Context()
	want := 20 * time.Minute
	if budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
		want = budget
	}
	start := (clock.RealClock{}).Now()
	calls := 0
	client := ruleLoadClient(t, func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 3 {
			deadline, ok := req.Context().Deadline()
			if !ok || deadline.After(start.Add(want)) {
				t.Fatal("recovery deadline missing or moved")
			}
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		r := ruleArchiveResponse(t)
		r.Body = brokenSourceBody{io.ErrUnexpectedEOF}
		return r, nil
	})
	client.now = (clock.RealClock{}).Now
	client.wait = wait
	client.jitter = func(d time.Duration) time.Duration { return d }
	path := filepath.Join(t.TempDir(), "src")
	err := client.Load(ctx, ruleArtifact(), path)
	if err == nil || err.Error() != failure(reasonTransfer).Error() || calls != 3 || client.now().Sub(start) != want {
		t.Fatalf("Load=%v requests=%d elapsed=%s", err, calls, client.now().Sub(start))
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("expired recovery published an archive")
	}
}
