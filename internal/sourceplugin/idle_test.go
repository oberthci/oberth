package sourceplugin

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/sourcedelivery"
	"k8s.io/utils/clock"
)

// Real HTTP/TLS over net.Pipe keeps both ends open while virtual time passes.
// The stalled peer sends neither EOF nor reset; only the client ends the read.
func silentClient(t *testing.T, certificate tls.Certificate, reply func(int, net.Conn)) (*Client, *int) {
	t.Helper()
	cfg := config(t)
	cfg.ServerName = "example.com"
	cfg.CAPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]})
	cfg.Now = (clock.RealClock{}).Now
	cfg.Wait = wait
	cfg.Jitter = func(time.Duration) time.Duration { return time.Second }
	calls := new(int)
	cfg.DialContext = func(context.Context, string, string) (net.Conn, error) {
		left, right := net.Pipe()
		*calls++
		attempt := *calls
		go func() {
			defer right.Close()
			conn := tls.Server(right, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}})
			request, err := http.ReadRequest(bufio.NewReader(conn))
			if err != nil {
				t.Error(err)
				return
			}
			_, err = io.Copy(io.Discard, request.Body)
			if err != nil {
				t.Error(err)
				return
			}
			_ = request.Body.Close()
			reply(attempt, conn)
		}()
		return left, nil
	}
	client, err := New(cfg)
	identityOK(t, err)
	return client, calls
}

func sourceChunks(t *testing.T, conn net.Conn, chunks []string, delay time.Duration, finish bool) {
	t.Helper()
	_, err := fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Type: %s\r\nTransfer-Encoding: chunked\r\nTrailer: %s\r\n\r\n", sourcedelivery.LoadContentType, sourcedelivery.ReceiptTrailer)
	if err != nil {
		t.Error(err)
		return
	}
	for _, chunk := range chunks {
		time.Sleep(delay)
		if _, err := fmt.Fprintf(conn, "%x\r\n%s\r\n", len(chunk), chunk); err != nil {
			t.Error(err)
			return
		}
	}
	if finish {
		receipt := ruleArchiveResponse(t).Trailer.Get(sourcedelivery.ReceiptTrailer)
		_, _ = fmt.Fprintf(conn, "0\r\n%s: %s\r\n\r\n", sourcedelivery.ReceiptTrailer, receipt)
	} else {
		// Stay connected and silent until the client's idle bound closes its end.
		_, _ = io.Copy(io.Discard, conn)
	}
}

func TestSilentSourceConnectionRecoversWithinLoad(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	certificate := server.TLS.Certificates[0]
	server.Close()
	for _, mode := range []string{"complete", "corrupt", "forbidden"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := (clock.RealClock{}).Now()
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer cancel()
				client, calls := silentClient(t, certificate, func(attempt int, conn net.Conn) {
					if attempt == 1 {
						sourceChunks(t, conn, []string{"partial"}, 0, false)
						return
					}
					if mode == "forbidden" {
						_, _ = io.WriteString(conn, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
						return
					}
					data := "archive"
					if mode == "corrupt" {
						data = "private corrupt bytes"
					}
					sourceChunks(t, conn, []string{data}, 0, true)
				})
				defer client.Close()
				path := filepath.Join(t.TempDir(), "source.tgz")
				identityOK(t, os.WriteFile(path, []byte("existing"), 0600))
				err := client.Load(ctx, ruleArtifact(), path)
				if *calls != 2 || client.now().Sub(start) != 31*time.Second {
					t.Fatalf("calls=%d elapsed=%s error=%v", *calls, client.now().Sub(start), err)
				}
				if mode == "complete" {
					data, readErr := os.ReadFile(path)
					if err != nil || readErr != nil || string(data) != "archive" {
						t.Fatalf("Load=%v read=%v data=%q", err, readErr, data)
					}
				} else {
					want := reasonReceipt
					if mode == "forbidden" {
						want = reasonDenied
					}
					if err == nil || err.Error() != failure(want).Error() {
						t.Fatalf("Load=%v", err)
					}
					checkUnpublishedArchive(t, path)
				}
			})
		})
	}
}

func TestSilentSourceRecoveryHasOneDeadline(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	certificate := server.TLS.Certificates[0]
	server.Close()
	for _, budget := range []time.Duration{0, 5 * time.Second, 45 * time.Second} {
		t.Run(budget.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				want := 30*time.Second + 20*time.Minute
				if budget > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, budget)
					defer cancel()
					want = budget
				}
				client, calls := silentClient(t, certificate, func(_ int, conn net.Conn) { sourceChunks(t, conn, nil, 0, false) })
				defer client.Close()
				start := client.now()
				path := filepath.Join(t.TempDir(), "source.tgz")
				identityOK(t, os.WriteFile(path, []byte("existing"), 0600))
				err := client.Load(ctx, ruleArtifact(), path)
				if err == nil || err.Error() != failure(reasonTransfer).Error() || client.now().Sub(start) != want {
					t.Fatalf("Load=%v elapsed=%s want=%s calls=%d", err, client.now().Sub(start), want, *calls)
				}
				if budget == 5*time.Second && *calls != 1 {
					t.Fatalf("cancelled step retried: %d", *calls)
				}
				checkUnpublishedArchive(t, path)
			})
		})
	}
}

func TestSourceIdleLimitAllowsContinuousProgress(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	certificate := server.TLS.Certificates[0]
	server.Close()
	synctest.Test(t, func(t *testing.T) {
		client, calls := silentClient(t, certificate, func(_ int, conn net.Conn) { sourceChunks(t, conn, []string{"arc", "hiv", "e"}, 20*time.Second, true) })
		defer client.Close()
		start := client.now()
		path := filepath.Join(t.TempDir(), "source.tgz")
		err := client.Load(t.Context(), ruleArtifact(), path)
		data, readErr := os.ReadFile(path)
		if err != nil || readErr != nil || string(data) != "archive" || *calls != 1 || client.now().Sub(start) != time.Minute {
			t.Fatalf("Load=%v read=%v calls=%d elapsed=%s", err, readErr, *calls, client.now().Sub(start))
		}
	})
}
