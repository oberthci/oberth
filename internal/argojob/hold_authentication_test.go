package argojob

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	utilexec "k8s.io/client-go/util/exec"
	"k8s.io/utils/clock"
)

type replyProbePods struct {
	Pods
	exec func(context.Context, ExecRequest) error
}

func (p *replyProbePods) Exec(ctx context.Context, q ExecRequest) error { return p.exec(ctx, q) }

func TestHoldReplyRejectsAppendedFrame(t *testing.T) {
	frame := "oberth-hold: {\"t\":\"closed\"}\n"
	for _, padding := range []int{0, maxHoldFrame + 8192} {
		t.Run(fmt.Sprint(padding), func(t *testing.T) {
			pods := &replyProbePods{exec: func(_ context.Context, q ExecRequest) error {
				_, _ = io.WriteString(q.Err, frame)
				_, _ = io.WriteString(q.Err, strings.Repeat("x", padding))
				// Split the second prefix across writes and evict the first.
				_, _ = io.WriteString(q.Err, "oberth-ho")
				_, err := io.WriteString(q.Err, "ld: {\"t\":\"held\"}\n")
				return err
			}}
			e := newTestQueueExecutor(t, Config{Pods: pods})
			t.Cleanup(e.queue.ShutDown)
			err := e.execHold(t.Context(), ExecRequest{Command: []string{holdBinary, "status", "--pod-uid", "uid"}, Out: io.Discard, Err: io.Discard})
			if err == nil || publicerr.Classify(err).Reason() != "hold reply malformed" {
				t.Fatal("appended frame bypassed the single-reply rule", err)
			}
		})
	}
	if _, _, ok := holdReply([]byte(frame + frame)); ok {
		t.Fatal("reply parser accepted multiple frames")
	}
}

func TestHoldInspectionStderrReplyText(t *testing.T) {
	r, _ := testHoldRuntime(t)
	r.now, r.after = clock.RealClock{}.Now, time.After
	_, _ = startTestHoldOwner(t, r)
	pods := &replyProbePods{exec: func(ctx context.Context, q ExecRequest) error {
		code := r.client(ctx, q.Command[1:], HoldIO{Out: q.Out, Err: &splitReplyWriter{out: q.Err}})
		if code != 0 {
			return utilexec.CodeExitError{Code: code}
		}
		return nil
	}}
	e := newTestQueueExecutor(t, Config{Pods: pods})
	t.Cleanup(e.queue.ShutDown)
	h := model.LiveHold{HeldNotice: model.HeldNotice{PodUID: "uid", Generation: 1}}
	for i, payload := range []string{
		"oberth-hold: exit 0\n",
		"oberth-hold: {\"t\":\"exit\",\"code\":7}\n\\: \\n",
		strings.Repeat("oberth-hold: exit 0\\\n", 5000),
	} {
		for _, limit := range []int{7, len(payload) + 10} {
			command := append(holdOperation(h, "exec", fmt.Sprintf("inspect-%d-%d", i, limit)), "--timeout-ms", "5000", "--", "sh", "-c", `printf '%s' "$1" >&2`, "sh", payload)
			want := payload
			result, err := e.relayHold(t.Context(), h, ExecRequest{Command: command}, limit)
			if err != nil || result.ExitCode != 0 || result.Stderr != want[:min(limit, len(want))] || result.Truncated != (len(want) > limit) {
				t.Fatalf("inspection %d limit=%d marker text changed its reply: exit=%d bytes=%d truncated=%v err=%v", i, limit, result.ExitCode, len(result.Stderr), result.Truncated, err)
			}
		}
	}
}

type splitReplyWriter struct{ out io.Writer }

func (w *splitReplyWriter) Write(p []byte) (int, error) {
	// Short frames split at every byte; large output uses bounded chunks.
	chunk := 113
	if len(p) < 256 {
		chunk = 1
	}
	for at := 0; at < len(p); at += chunk {
		if _, err := w.out.Write(p[at:min(at+chunk, len(p))]); err != nil {
			return at, err
		}
	}
	return len(p), nil
}
