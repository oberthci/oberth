package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	utilexec "k8s.io/client-go/util/exec"
)

func TestExecRequiresItsOwnCompleteReply(t *testing.T) {
	for _, mode := range []string{"missing", "lost", "malformed", "transport", "operation", "generation", "wrong-exit"} {
		t.Run(mode, func(t *testing.T) { checkIncompleteExecReply(t, mode) })
	}
}

func TestExecPermissionRemedyNeedsConfirmedFailure(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		code       int
		stdout     bool
		lost       bool
		want       bool
	}{
		{"python absolute", "PermissionError: [Errno 13] Permission denied: '/work/src/index.json'", 1, false, false, true},
		{"python relative", "PermissionError: [Errno 13] Permission denied: 'index.json'", 1, false, false, true},
		{"shell", "sh: /work/src/index.json: permission denied", 2, false, false, true},
		{"read-only", "/work/src/index.json: Read-only file system", 1, false, false, true},
		{"stdout", "Permission denied: /work/src/index.json", 1, true, false, true},
		{"success", "Permission denied: /work/src/index.json", 0, false, false, false},
		{"uncertain", "Permission denied: /work/src/index.json", 1, false, true, false},
		{"unrelated", "ValueError: /work/src/index.json", 1, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, p, b := inspectFixture(t)
			e := newTestExecutor(t, c)
			holds, err := e.Holds(t.Context(), b)
			compositionOK(t, err)
			prior := p.ExecFunc
			p.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				if q.Command[1] == "status" {
					return prior(ctx, q)
				}
				output := q.Err
				if tc.stdout {
					output = q.Out
				}
				_, _ = io.WriteString(output, tc.text+"\n")
				if tc.lost {
					return errors.New("reply lost")
				}
				generation, id := frameIdentity(q.Command)
				_, _ = fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"exit\",\"code\":%d,\"generation\":%d,\"operation_id\":%q}\n", tc.code, generation, id)
				return nil
			}
			out, err := e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: b, Hold: holds[0], Command: []string{"python3", "generate.py"}, BeforeExec: func(context.Context) error { return nil }})
			if (err != nil) != tc.lost || (out.Remedy != "") != tc.want || !strings.Contains(out.Stdout+out.Stderr, tc.text) {
				t.Fatal("wrong permission remedy or lost output", out, err)
			}
		})
	}
}

func checkIncompleteExecReply(t *testing.T, mode string) {
	t.Helper()
	c, _, p, b := inspectFixture(t)
	e := newTestExecutor(t, c)
	holds, err := e.Holds(t.Context(), b)
	compositionOK(t, err)
	prior, calls := p.ExecFunc, 0
	p.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "status" {
			return prior(ctx, q)
		}
		calls++
		_, _ = fmt.Fprint(q.Out, "partial output")
		return incompleteExecReply(mode, q)
	}
	out, err := e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: b, Hold: holds[0], Command: []string{"repair"}, BeforeExec: func(context.Context) error { return nil }})
	if err == nil || out.ExitCode == 0 || out.Stdout != "partial output" || calls != 1 {
		t.Fatal("uncertain exec reported success or replayed", out, err, calls)
	}
}

func incompleteExecReply(mode string, q argojob.ExecRequest) error {
	generation, id := frameIdentity(q.Command)
	switch mode {
	case "missing":
		return nil
	case "lost":
		return errors.New("stream lost")
	case "malformed":
		_, _ = fmt.Fprint(q.Err, "oberth-hold: {")
		return nil
	case "operation":
		id = "another-command"
	case "generation":
		generation++
	}
	_, _ = fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"exit\",\"generation\":%d,\"operation_id\":%q}\n", generation, id)
	if mode == "wrong-exit" {
		return utilexec.CodeExitError{Code: 7, Err: errors.New("reply lost")}
	}
	if mode == "transport" {
		return errors.New("stream lost")
	}
	return nil
}

func TestExecAcceptsConfirmedRemoteExits(t *testing.T) {
	for _, code := range []int{0, 7, 120, 121, 122, 123, 124, 137, 255} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			c, _, p, b := inspectFixture(t)
			e := newTestExecutor(t, c)
			holds, err := e.Holds(t.Context(), b)
			compositionOK(t, err)
			prior := p.ExecFunc
			p.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				if q.Command[1] == "status" {
					return prior(ctx, q)
				}
				generation, id := frameIdentity(q.Command)
				_, _ = fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"exit\",\"code\":%d,\"generation\":%d,\"operation_id\":%q}\n", code, generation, id)
				if code == 0 {
					return nil
				}
				return utilexec.CodeExitError{Code: code, Err: errors.New("remote command failed")}
			}
			out, err := e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: b, Hold: holds[0], Command: []string{"repair"}, BeforeExec: func(context.Context) error { return nil }})
			if err != nil || out.ExitCode != code {
				t.Fatal(out, err)
			}
		})
	}
}
