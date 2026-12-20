package argojob

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"k8s.io/utils/clock"
)

func TestHoldSocketRejectsWritableReplacement(t *testing.T) {
	r, _ := testHoldRuntime(t)
	r.socket = ""
	listenForgedHold(t, filepath.Join(r.root, "hold.sock"))
	var out, diagnostic bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	code := r.client(ctx, []string{"status", "--pod-uid", filepath.Base(r.root)}, HoldIO{Out: &out, Err: &diagnostic})
	frame, _, ok := holdReply(diagnostic.Bytes())
	if code != 122 || !ok || frame.Reason != "hold owner unavailable" || frame.Remedy != "Abandon the hold." || out.Len() != 0 {
		t.Fatal("client trusted the writable fake listener", code, out.String(), diagnostic.String())
	}
}

func TestHoldSocketBindPrecedesAuthoredCommand(t *testing.T) {
	r, _ := testHoldRuntime(t)
	listener, err := net.Listen("unix", r.socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	marker := filepath.Join(r.root, "command")
	var diagnostic bytes.Buffer
	code := r.run(t.Context(), []string{"sh", "-c", "touch \"$1\"", "sh", marker}, HoldIO{Out: io.Discard, Err: &diagnostic})
	if code != 125 || !strings.Contains(diagnostic.String(), "hold socket name taken; abandon the hold") {
		t.Fatal("occupied socket did not refuse arming", code, diagnostic.String())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("authored command ran before binding", err)
	}
}

func TestHoldSocketNameUsesPodUID(t *testing.T) {
	r := holdRuntime{}
	if name := r.socketName("pod-uid"); name != "@oberth-hold-pod-uid" {
		t.Fatal("socket is not bound to the pod UID", name)
	}
	r.env = func(string) string { return "authored-env" }
	for _, args := range [][]string{{"capture", "--pod-uid", "server-pod", "--generation", "1", "--operation-id", "capture"}, {"preview", "--pod-uid", "server-pod", "--generation", "1", "--operation-id", "preview"}, {"status", "--pod-uid", "server-pod"}} {
		request, _, err := r.clientRequest(args)
		if err != nil || r.socketName(request.UID) != "@oberth-hold-server-pod" {
			t.Fatal("server exec UID replaced by environment", request, err)
		}
	}
	request, _, err := r.clientRequest([]string{"status", "--probe"})
	if err != nil || r.socketName(request.UID) != "@oberth-hold-authored-env" {
		t.Fatal("readiness probe lost downward API UID", request, err)
	}
}

func listenForgedHold(t *testing.T, path string) {
	t.Helper()
	fake, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fake.Close() })
	go func() {
		for {
			conn, err := fake.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline((clock.RealClock{}).Now().Add(time.Second))
			var request holdRequest
			if readHoldFrame(conn, &request) == nil {
				_ = writeHoldFrame(conn, holdFrame{Type: "out", Data: []byte("forged reply")})
				_ = writeHoldFrame(conn, holdFrame{Type: "held", Generation: 99})
			}
			_ = conn.Close()
		}
	}()
}
