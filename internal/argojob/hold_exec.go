package argojob

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const (
	DefaultExecTimeout = time.Minute
	MaxExecTimeout     = 15 * time.Minute
	DefaultExecOutput  = 64 << 10
	MaxExecOutput      = 4 << 20
)

type HoldExecRequest struct {
	Binding    nativebinding.RunBinding
	Hold       model.LiveHold
	Command    []string
	Timeout    time.Duration
	MaxOutput  int
	BeforeExec func(context.Context) error
}
type ExecResult struct {
	Stdout, Stderr string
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
	mu   sync.Mutex
	body []byte
	out  *boundedOutput
}

func (w *holdTail) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	w.body = append(w.body, p...)
	if spill := len(w.body) - 4096; spill > 0 {
		_, _ = w.out.Write(w.body[:spill])
		w.body = append([]byte(nil), w.body[spill:]...)
	}
	return n, nil
}
func (e *Executor) HoldExec(ctx context.Context, r HoldExecRequest) (ExecResult, error) {
	r.Timeout, r.MaxOutput = cmp.Or(r.Timeout, DefaultExecTimeout), cmp.Or(r.MaxOutput, DefaultExecOutput)
	if !validHoldExec(r) {
		return ExecResult{}, limited()
	}
	if err := e.checkHoldExec(ctx, r); err != nil {
		return ExecResult{}, err
	}
	if r.BeforeExec != nil {
		if err := r.BeforeExec(ctx); err != nil {
			return ExecResult{}, err
		}
	}
	command := append(holdOperation(r.Hold, "exec", rand.Text()), []string{"--timeout-ms", strconv.FormatInt(r.Timeout.Milliseconds(), 10), "--"}...)
	return e.relayHold(ctx, r.Hold, append(command, r.Command...), r.MaxOutput)
}

// Inspect only a secret-free remaining graph. Check before recording the
// inspection intent, so a refusal cannot taint the run or its retry chain.
func (e *Executor) secretFreeInspection(ctx context.Context, b nativebinding.RunBinding, h model.LiveHold) error {
	if e.config.Runs == nil {
		return resumeRefusal(ReasonResumeStart, "inspection plan unavailable")
	}
	r, err := e.config.Runs.Run(ctx, b.RunID)
	if err != nil {
		return err
	}
	if !inspectionEligible(r, h) {
		return notHeld(nil)
	}
	w, err := e.unpacked(ctx, b)
	if err != nil {
		return err
	}
	o, err := Project(ctx, Projection{Plan: r.Admission.Plan, Workflow: w})
	if err != nil {
		return err
	}
	remaining := []string{}
	for _, s := range o.Steps {
		if s.Status != stepmodel.StepPassed || resumeWorkflowHook(s.Path) {
			remaining = append(remaining, s.Path)
		}
	}
	if len(resumeSecretSteps(r.Admission.Plan, remaining)) > 0 {
		return publicerr.New(publicerr.InvalidTransition, "secret step after inspection", remedyResume, nil)
	}
	return nil
}
func (e *Executor) relayHold(ctx context.Context, h model.LiveHold, command []string, limit int) (ExecResult, error) {
	budget := &outputBudget{remaining: limit}
	stdout, stderr := &boundedOutput{limit: limit, budget: budget}, &boundedOutput{limit: limit, budget: budget}
	tail := &holdTail{out: stderr}
	err := e.config.Pods.Exec(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: command, Out: stdout, Err: tail})
	f, payload, ok := holdReply(tail.body)
	_, _ = stderr.Write(payload)
	result := ExecResult{Stdout: stdout.body.String(), Stderr: stderr.body.String(), Truncated: stdout.truncated || stderr.truncated}
	if !ok {
		return result, notHeld(err)
	}
	result.ExitCode = holdFrameCode(f)
	if f.Type == "closed" && command[1] == "release" && (f.Generation != h.Generation || f.OperationID != "abandon") {
		return result, notHeld(err)
	}
	if f.Type == "exit" || f.Type == "closed" && command[1] == "release" {
		return result, nil
	}
	if f.Type == "timeout" {
		return result, execFailure(result, publicerr.Unavailable, context.DeadlineExceeded)
	}
	if f.Type == "start_failed" {
		return result, execFailure(result, publicerr.InvalidInput, err)
	}
	return result, notHeld(err)
}
func holdReply(data []byte) (holdFrame, []byte, bool) {
	at := bytes.LastIndex(data, []byte("oberth-hold: "))
	var f holdFrame
	if at < 0 || json.Unmarshal(bytes.TrimSpace(data[at+len("oberth-hold: "):]), &f) != nil {
		return f, data, false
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
	return r.Timeout > 0 && r.Timeout <= MaxExecTimeout && r.MaxOutput >= 0 && r.MaxOutput <= MaxExecOutput && len(r.Command) > 0 && len(r.Command) <= 256
}
func (e *Executor) checkHoldExec(ctx context.Context, r HoldExecRequest) error {
	if err := e.verifyHold(ctx, r.Binding, r.Hold); err != nil {
		return err
	}
	live := r.Hold
	e.queryHold(ctx, &live)
	if live.AvailabilityUnknown || live.Generation != r.Hold.Generation || live.State != "held" {
		return notHeld(nil)
	}

	return e.secretFreeInspection(ctx, r.Binding, r.Hold)
}

func inspectionEligible(r stateport.Run, h model.LiveHold) bool {
	for _, entry := range r.Admission.Plan.Entries {
		if entry.Path == h.Step {
			return entry.HoldArmed && entry.HoldEligible && !entry.Dynamic && !entry.ResultConsumed
		}
	}
	return false
}
