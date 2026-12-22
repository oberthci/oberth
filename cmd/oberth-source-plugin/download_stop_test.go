package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	artifact "github.com/argoproj/argo-workflows/v4/pkg/apiclient/artifact"
	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	wffake "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"github.com/oberthci/oberth/internal/sourceplugin"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

// Stop follows observed bytes, never a guessed deploy delay. The fixture uses
// real SQLite and HTTPS; fake Argo retains the same Workflow throughout Load.
func TestServerStopDuringLargeSourceDownload(t *testing.T) {
	for _, mode := range []string{"cancel requests", "close connection"} {
		t.Run(mode, func(t *testing.T) { testDownloadStop(t, mode) })
	}
}

func testDownloadStop(t *testing.T, mode string) {
	t.Helper()
	archive, treeDigest := largeSourceTree(t)
	d := newStoredSource(t, sourcecontract.Binding{
		Template: "build", Artifact: "source", Path: "/work/src",
		Revision:   sourcecontract.Revision{Repository: "origin/team/widget", Commit: strings.Repeat("a", 40)},
		Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main},
	})
	binding := d.bind(t)
	native := wffake.NewSimpleClientset(&wfv1.Workflow{ObjectMeta: meta.ObjectMeta{
		Namespace: binding.Workflow.Namespace, Name: binding.Workflow.Name, UID: "stored-uid",
	}})
	requests, stages, waits := 0, 0, 0
	var servers []*httptest.Server
	var stoppedBytes int
	start := func(interrupt bool) *httptest.Server {
		root, stop := context.WithCancel(t.Context())
		t.Cleanup(stop)
		delivery := sourcedelivery.New(sourcedelivery.Config{
			Now:     clock.RealClock{}.Now,
			Budgets: &sourcedelivery.Budgets{Exports: 1, Archives: 2, Transfers: 2, Auth: 10, WorkflowWaiters: 16},
			Authenticate: func(ctx context.Context, token string) (sourcedelivery.Caller, error) {
				w, err := native.ArgoprojV1alpha1().Workflows(binding.Workflow.Namespace).Get(ctx, binding.Workflow.Name, meta.GetOptions{})
				if token != "bound-token" || err != nil {
					return sourcedelivery.Caller{}, &sourcedelivery.Failure{Code: "forbidden"}
				}
				return sourcedelivery.Caller{Namespace: w.Namespace, Workflow: w.Name, UID: string(w.UID)}, nil
			},
			Run: func(ctx context.Context, id string) (sourcedelivery.Run, error) {
				return storedSource(ctx, d.state, id)
			},
			Stage: func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
				stages++
				return sourcedelivery.Staged{Body: io.NopCloser(bytes.NewReader(archive)), Bytes: 8 << 20}, nil
			},
		})
		s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			if interrupt {
				w = &stopDownloadWriter{ResponseWriter: w, stop: stop, abrupt: mode == "close connection", bytes: &stoppedBytes}
			}
			delivery.ServeHTTP(w, r.WithContext(root))
		}))
		s.StartTLS()
		servers = append(servers, s)
		t.Cleanup(s.Close)
		return s
	}
	first := start(true)
	oldAdmission, err := d.state.Run(t.Context(), "run-1")
	storeOK(t, err)
	cfg := sourceplugin.Config{
		Endpoint: first.URL, ServerName: "example.com", TokenFile: pluginIdentity(t), Now: clock.RealClock{}.Now,
		CAPEM:  pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: first.Certificate().Raw}),
		Jitter: func(time.Duration) time.Duration { return time.Nanosecond },
	}
	// Redirect the same trusted origin to the replacement listener after the
	// request ends. Every response is still authenticated and receipt checked.
	var client *sourceplugin.Client
	path := filepath.Join(t.TempDir(), "source.tgz")
	storeOK(t, os.WriteFile(path, []byte("previous"), 0600))
	cfg.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if waits > 1 {
			return errors.New("unexpected extra wait")
		}
		first.Close()
		storeOK(t, d.state.Close())
		d.state, err = store.Open(ctx, d.path, store.DefaultOptions(instant))
		storeOK(t, err)
		checkPartialDiscarded(t, path)
		start(false)
		return nil
	}
	// Reuse the initial server certificate on the replacement server and dial
	// its actual listener. No sleeps, outage duration or native retries.
	cfg.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, servers[len(servers)-1].Listener.Addr().String())
	}
	client, err = sourceplugin.New(cfg)
	storeOK(t, err)
	defer client.Close()
	input := &artifact.Artifact{Plugin: &artifact.PluginArtifact{Name: "oberth", Key: "run-1", Configuration: `{"version":1,"kind":"main"}`}}
	err = client.Load(t.Context(), input, path)
	t.Logf("stop after %d of %d archive bytes; Load=%v requests=%d stages=%d waits=%d", stoppedBytes, len(archive), err, requests, stages, waits)
	storeOK(t, err)
	if stoppedBytes < 64<<10 || stoppedBytes >= len(archive) || requests != 2 || stages != 2 || waits != 1 {
		t.Fatal("download did not restart exactly once in the same Load")
	}
	checkDownloadRun(t, d, oldAdmission)
	checkDownloadNative(t, native)
	checkDownloadedTree(t, path, treeDigest)
}

func checkPartialDiscarded(t *testing.T, path string) {
	t.Helper()
	entries, readErr := os.ReadDir(filepath.Dir(path))
	if readErr != nil || len(entries) != 1 {
		t.Fatalf("interrupted archive survived into restart: %v %v", entries, readErr)
	}
	body, readErr := os.ReadFile(path)
	if readErr != nil || string(body) != "previous" {
		t.Fatal("partial transfer was published", readErr)
	}
}

func checkDownloadNative(t *testing.T, native *wffake.Clientset) {
	t.Helper()
	for _, action := range native.Actions() {
		if action.GetVerb() != "get" {
			t.Fatal("download restart mutated Argo", action.GetVerb())
		}
	}
}

func checkDownloadRun(t *testing.T, d *durableSource, before stateport.Run) {
	t.Helper()
	after, err := d.state.Run(t.Context(), "run-1")
	storeOK(t, err)
	if after.Revision != before.Revision || after.Admission.Digest != before.Admission.Digest || after.Origin.WorkflowUID != before.Origin.WorkflowUID {
		t.Fatal("download restart changed the stored run")
	}
}

func checkDownloadedTree(t *testing.T, path, treeDigest string) {
	t.Helper()
	file, err := os.Open(path)
	storeOK(t, err)
	defer file.Close()
	gz, err := gzip.NewReader(file)
	storeOK(t, err)
	defer gz.Close()
	digest := sha256.New()
	_, err = io.Copy(digest, gz)
	storeOK(t, err)
	if fmt.Sprintf("%x", digest.Sum(nil)) != treeDigest {
		t.Fatal("delivered tree differs from the admitted archive")
	}
}

type stopDownloadWriter struct {
	http.ResponseWriter
	stop   context.CancelFunc
	abrupt bool
	bytes  *int
}

func (w *stopDownloadWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *stopDownloadWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	*w.bytes += n
	if *w.bytes >= 64<<10 {
		_ = http.NewResponseController(w.ResponseWriter).Flush()
		w.stop()
		if w.abrupt {
			panic(http.ErrAbortHandler)
		}
	}
	return n, err
}

func largeSourceTree(t *testing.T) ([]byte, string) {
	t.Helper()
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	digest := sha256.New()
	tr := tar.NewWriter(io.MultiWriter(gz, digest))
	random := rand.New(rand.NewPCG(1, 2))
	for i := range 128 {
		data := make([]byte, 64<<10)
		for j := range data {
			data[j] = byte(random.Uint32())
		}
		storeOK(t, tr.WriteHeader(&tar.Header{Name: fmt.Sprintf("tree/file-%03d", i), Mode: 0444, Size: int64(len(data))}))
		_, err := tr.Write(data)
		storeOK(t, err)
	}
	storeOK(t, tr.Close())
	storeOK(t, gz.Close())
	return archive.Bytes(), fmt.Sprintf("%x", digest.Sum(nil))
}
