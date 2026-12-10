package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	kclock "k8s.io/utils/clock"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

// InstantHoldTransportForTest runs the helper's real socket, dispatch loop and
// authored process. Only the container transport and native collector are local.
func InstantHoldTransportForTest(t *testing.T, h model.LiveHold, code int) (func(context.Context, ExecRequest) error, func() []byte) {
	t.Helper()
	root := holdTempDir(t)
	clock := newHoldTestClock()
	// A controlled logical clock must not supply absolute real socket deadlines.
	clock.advance(-time.Hour)
	values := map[string]string{"OBERTH_HOLD_ATTEMPT": "0", "OBERTH_HOLD_LIMIT": "0", "OBERTH_HOLD_TTL": "1200", "OBERTH_HOLD_NOTICE_TTL": "1200", "OBERTH_HOLD_POD_UID": h.PodUID, "OBERTH_HOLD_PROTOCOL": "3"}
	r := holdRuntime{root: root, socket: filepath.Join(root, "hold.sock"), listen: listenTestHoldSocket, start: startInspection, env: func(key string) string { return values[key] }, now: kclock.RealClock{}.Now, after: clock.After, signals: make(chan os.Signal, 8), rerunPeer: func(net.Conn) bool { return true }}
	marker := filepath.Join(root, "fixed")
	command := []string{"sh", "-c", fmt.Sprintf(`test -f "$1" && exit %d; exit 7`, code), "sh", marker}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	diagnostic := &holdReadyWriter{ready: make(chan struct{})}
	go func() { defer close(done); r.run(ctx, command, HoldIO{Out: io.Discard, Err: diagnostic}) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-diagnostic.ready:
	case <-t.Context().Done():
		t.Fatal("helper did not enter hold")
	}
	finished := false
	transport := func(ctx context.Context, q ExecRequest) error {
		if finished {
			return errors.New(`container not found ("main")`)
		}
		if q.Command[1] != "rerun" {
			if status := r.client(ctx, q.Command[1:], HoldIO{Out: q.Out, Err: q.Err}); status != 0 {
				return fmt.Errorf("helper status %d", status)
			}
			return nil
		}
		if err := os.WriteFile(marker, []byte("fixed"), 0600); err != nil {
			t.Fatal(err)
		}
		if status := r.client(ctx, q.Command[1:], HoldIO{Out: io.Discard, Err: io.Discard}); status != 0 {
			t.Fatalf("real dispatch failed: %d", status)
		}
		if code != 0 {
			waitFailedHoldResult(t, ctx, r, q.Command)
			cancel()
		}
		<-done
		finished = true
		return errors.New(`container not found ("main")`)
	}
	return transport, func() []byte {
		t.Helper()
		return readInstantHoldReceipt(t, root, code)
	}
}

// A failed rerun enters the next hold; retain its receipt before ending it.
func waitFailedHoldResult(t *testing.T, ctx context.Context, r holdRuntime, command []string) {
	t.Helper()
	for {
		var out bytes.Buffer
		status := r.client(ctx, append([]string{"status"}, command[2:]...), HoldIO{Out: io.Discard, Err: &out})
		frame, _, ok := holdReply(out.Bytes())
		if status == 0 && ok && frame.Type == "result" {
			return
		}
		if err := ctx.Err(); err != nil {
			t.Fatal(err)
		}
	}
}

func readInstantHoldReceipt(t *testing.T, root string, code int) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(root, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result holdTerminalResult
	if err = json.Unmarshal(body, &result); err != nil || result.Result == nil || result.Result.ExitCode != code {
		t.Fatal("helper did not retain the authored exit", string(body), err)
	}
	return body
}
