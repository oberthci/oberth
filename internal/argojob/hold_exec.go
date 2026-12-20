package argojob

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	utilexec "k8s.io/client-go/util/exec"
)

const (
	DefaultExecTimeout = time.Minute
	MaxExecTimeout     = 15 * time.Minute
	DefaultExecOutput  = 64 << 10
	MaxExecOutput      = 4 << 20
	generatorRemedy    = "For /work/src outputs: cat f > f.tmp && mv f.tmp f; then rerun the generator in this hold."
)

type HoldExecRequest struct {
	Binding    nativebinding.RunBinding
	Hold       model.LiveHold
	Stdin      string
	Command    []string
	Timeout    time.Duration
	MaxOutput  int
	BeforeExec func(context.Context) error
	SecretPush func(context.Context) error
}
type ExecResult struct {
	Stdout, Stderr string
	Remedy         string
	ExitCode       int
	Truncated      bool
}
type outputBudget struct {
	mu        sync.Mutex
	remaining int
}
type boundedOutput struct {
	budget    *outputBudget
	mu        sync.Mutex
	body      bytes.Buffer
	limit     int
	truncated bool
}

func (w *boundedOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	size := len(p)
	n := min(size, max(0, w.limit-w.body.Len()))
	if w.budget != nil {
		w.budget.mu.Lock()
		n = min(n, w.budget.remaining)
		w.budget.remaining -= n
		w.budget.mu.Unlock()
	}
	_, _ = w.body.Write(p[:n])
	w.truncated = w.truncated || n < size
	return size, nil
}

type holdTail struct {
	mu     sync.Mutex
	body   []byte
	out    io.Writer
	frames int
	suffix []byte
}

func (w *holdTail) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	marker := []byte("oberth-hold: ")
	joined := append(w.suffix, p...)
	w.frames += bytes.Count(joined, marker)
	w.suffix = bytes.Clone(joined[max(0, len(joined)-len(marker)+1):])
	w.body = append(w.body, p...)
	if spill := len(w.body) - 4096; spill > 0 {
		_, _ = w.out.Write(w.body[:spill])
		w.body = append([]byte(nil), w.body[spill:]...)
	}
	return n, nil
}
func (e *Executor) HoldExec(ctx context.Context, r HoldExecRequest) (ExecResult, error) {
	r.Timeout, r.MaxOutput = cmp.Or(r.Timeout, DefaultExecTimeout), cmp.Or(r.MaxOutput, DefaultExecOutput)
	if r.BeforeExec == nil {
		return ExecResult{}, publicerr.New(publicerr.InvalidInput, "inspection recording is required", "Use run_hold_exec to record assistance before inspection.", nil)
	}
	if !validHoldExec(r) {
		return ExecResult{}, limited()
	}
	if err := e.checkHoldExec(ctx, r); err != nil {
		return ExecResult{}, err
	}
	if !allowsHoldGit(r.Command) {
		return ExecResult{}, publicerr.New(publicerr.InvalidTransition, gitWriteReason, model.HoldGitWriteRemedy, nil)
	}
	if err := e.checkHoldExecInput(ctx, r); err != nil {
		return ExecResult{}, err
	}
	if err := r.BeforeExec(ctx); err != nil {
		return ExecResult{}, err
	}
	command := holdOperation(r.Hold, "exec", rand.Text())
	request := ExecRequest{}
	if r.Stdin != "" {
		command = append(command, "--stdin", "true")
		request.In = strings.NewReader(r.Stdin)
	}
	command = append(command, "--timeout-ms", strconv.FormatInt(r.Timeout.Milliseconds(), 10), "--")
	request.Command = append(command, r.Command...)
	return e.relayHold(ctx, r.Hold, request, r.MaxOutput)
}

func (e *Executor) checkHoldExecInput(ctx context.Context, r HoldExecRequest) error {
	if r.Stdin == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	frame, err := e.holdOperationStatus(ctx, r.Hold, rand.Text())
	if err != nil {
		return err
	}
	if frame.Type != "held" {
		return notHeld(nil)
	}
	if frame.StdinLimit < len(r.Stdin) {
		return publicerr.New(publicerr.InvalidTransition, "hold helper cannot accept stdin", "This hold uses an older helper; start a new run to send command stdin.", nil)
	}
	return nil
}

func (e *Executor) relayHold(ctx context.Context, h model.LiveHold, request ExecRequest, limit int) (ExecResult, error) {
	budget := &outputBudget{remaining: limit}
	stdout, stderr := &boundedOutput{limit: limit, budget: budget}, &boundedOutput{limit: limit, budget: budget}
	decoded := &holdStderr{out: stderr}
	tail := &holdTail{out: decoded}
	request.Pod, request.Container, request.Out, request.Err = h.PodName, "main", stdout, tail
	command := request.Command
	err := e.execHold(ctx, request)
	if holdRefusal(err) {
		return ExecResult{}, err
	}
	f, payload, ok := holdReply(tail.body)
	_, _ = decoded.Write(payload)
	result := ExecResult{Stdout: stdout.body.String(), Stderr: stderr.body.String(), ExitCode: -1, Truncated: stdout.truncated || stderr.truncated}
	if !ok || !completeHoldReply(f, h, command, err) {
		return result, execUnknown(err)
	}
	if command[1] == "exec" && f.Type == "exit" && !f.OpenBy.IsZero() {
		e.observeHoldClock(h, f)
	}
	return holdExecResult(result, f, command[1], err)
}

func holdExecResult(result ExecResult, f holdFrame, op string, err error) (ExecResult, error) {
	if f.Type == "exit" && op == "exec" || f.Type == "closed" && op == "release" {
		result.ExitCode = holdFrameCode(f)
		if op == "exec" {
			result.Remedy = execOutputRemedy(result)
		}
		return result, nil
	}
	if f.Type == "timeout" {
		result.ExitCode = holdFrameCode(f)
		return result, execFailure(result, publicerr.Unavailable, context.DeadlineExceeded)
	}
	if f.Type == "start_failed" {
		result.ExitCode = holdFrameCode(f)
		return result, execFailure(result, publicerr.InvalidInput, err)
	}
	if f.Type == "refused" && op == "exec" {
		if refusal := model.HoldGitInspectionError(f.Refusal); refusal != nil {
			return result, refusal
		}
	}
	return result, notHeld(err)
}

func execOutputRemedy(result ExecResult) string {
	if result.ExitCode <= 0 {
		return ""
	}
	diagnostic := strings.ToLower(result.Stderr + "\n" + result.Stdout)
	if strings.Contains(diagnostic, "permission denied") || strings.Contains(diagnostic, "read-only file system") {
		return generatorRemedy
	}
	return ""
}

func completeHoldReply(f holdFrame, h model.LiveHold, command []string, err error) bool {
	if f.Generation != h.Generation || f.OperationID != command[7] {
		return false
	}
	if err == nil {
		return true
	}
	var exit utilexec.ExitError
	return errors.As(err, &exit) && exit.Exited() && exit.ExitStatus() == holdFrameCode(f)
}

func execUnknown(cause error) error {
	return publicerr.New(publicerr.Unavailable, "Command outcome is unknown", "Read the current hold; never replay an inspection after an uncertain reply.", cause)
}
func holdReply(data []byte) (holdFrame, []byte, bool) {
	marker := []byte("oberth-hold: ")
	at := bytes.Index(data, marker)
	var f holdFrame
	if at < 0 || bytes.Count(data, marker) != 1 || json.Unmarshal(bytes.TrimSpace(data[at+len(marker):]), &f) != nil {
		return holdFrame{}, data, false
	}
	return f, data[:at], f.Type == "held" || f.Type == "rerunning" || f.Type == "result" || f.Type == "exit" || f.Type == "closed" || f.Type == "timeout" || f.Type == "refused" || f.Type == "start_failed"
}

func execFailure(result ExecResult, code publicerr.Code, cause error) error {
	reason, remedy := execStartReason, execStartRemedy
	if code == publicerr.Unavailable {
		reason, remedy = execTimeoutReason, execTimeoutRemedy
	}
	e := publicerr.New(code, reason, remedy, cause)
	raw, _ := json.Marshal(result)
	e.Detail = string(raw)
	return e
}

func validHoldExec(r HoldExecRequest) bool {
	return len(r.Stdin) <= model.MaxHoldStdin && r.Timeout > 0 && r.Timeout <= MaxExecTimeout && r.MaxOutput >= 0 && r.MaxOutput <= MaxExecOutput && len(r.Command) > 0 && len(r.Command) <= 256
}
func (e *Executor) checkHoldExec(ctx context.Context, r HoldExecRequest) error {
	if r.Hold.Generation < 1 {
		return notHeld(nil)
	}
	if err := e.currentHold(ctx, r.Binding, &r.Hold); err != nil {
		return holdActionError(err)
	}
	_, err := e.checkHoldEligibility(ctx, holdEligibilityRequest{binding: r.Binding, hold: &r.Hold, inspection: true, secretPush: r.SecretPush})
	if err != nil {
		return holdActionError(err)
	}
	run, err := e.config.Runs.Run(ctx, r.Binding.RunID)
	if err != nil {
		return err
	}
	if r.Hold.PatchOnly || patchOnlyStep(run, r.Hold.Step) {
		return assistpatch.Refuse("patch-only hold: exec disabled")
	}
	return nil
}
