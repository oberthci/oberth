package argojob

import (
	"cmp"
	"context"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
)

func (o *holdOwner) admitRerun(ctx context.Context, r holdRequest) holdFrame {
	if r.FixSHA == "" && o.sourceUnsealed() {
		return holdFrame{Type: "refused", Generation: r.Generation, OperationID: r.OperationID, Refusal: "hold_source_unsealed", Reason: "source capture required"}
	}
	o.rerunRefusal = nil
	o.pendingRerun = &r
	defer func() { o.pendingRerun = nil }()
	o.publishStatusLocked(true)
	wasClosing := o.closing
	o.stopLocked()
	if refusal := o.checkRerun(ctx); refusal != nil {
		if wasClosing {
			refusal.Remedy = model.HoldAbandonRemedy
		} else {
			o.closing = false
			o.stopped = make(chan struct{})
		}
		refusal.Generation, refusal.OperationID = r.Generation, r.OperationID
		o.rerunRefusal = refusal
		return *refusal
	}
	o.rerunRefusal = nil
	o.waitLocked(false)
	o.acceptCapture()
	o.dropCommitArchive()
	o.rerun = &r
	o.dispatch <- r
	return holdFrame{Type: "rerunning", Generation: r.Generation, OperationID: r.OperationID}
}

func (o *holdOwner) replyLocked(r holdRequest) holdFrame {
	f := holdFrame{Generation: o.generation, OperationID: r.OperationID}
	switch {
	case !validHoldRequest(r):
		f.Type, f.Reason = "refused", "invalid request"
	case o.patchOnly() && (r.Op == "exec" || r.Op == "rehydrate"):
		f.Type, f.Reason, f.PatchOnly = "refused", "patch-only hold: exec disabled", true
	case r.UID != o.config.uid || o.config.uid == "":
		f.Type, f.Reason = "refused", "Pod UID mismatch"
	default:
		return o.receiptLocked(r)
	}
	return f
}
func (o *holdOwner) receiptLocked(r holdRequest) holdFrame {
	if r.Op == "status" && o.rerunRefusal != nil && o.rerunRefusal.Generation == r.Generation && o.rerunRefusal.OperationID == r.OperationID {
		return *o.rerunRefusal
	}
	if result, ok := o.results[r.Generation]; ok && result.OperationID == r.OperationID && (r.Op == "rerun" || r.Op == "status") {
		return holdFrame{Type: "result", Generation: result.Generation, OperationID: result.OperationID, Code: result.ExitCode, Results: []model.HoldResult{result}}
	}
	if r.Op == "release" {
		return o.releaseLocked(r)
	}
	f := o.statusFrame(r.OperationID)
	if o.rerun != nil {
		return o.runningReply(r, f)
	}
	return o.heldReply(r, f)
}
func (o *holdOwner) statusFrame(id string) holdFrame {
	f := holdFrame{StdinLimit: model.MaxHoldStdin, Generation: o.generation, OperationID: id, HeldSince: o.heldSince, OfferedAt: o.offeredAt, TTL: int64(o.config.ttl.Seconds()), RemainingMS: max(0, o.remainingLocked().Milliseconds()), TTLPaused: !o.pausedAt.IsZero(), OriginalExit: o.originalExit, CommandDurationMS: o.commandDuration.Milliseconds()}
	if o.patchOnly() {
		f.Reason = patchOnlyHoldReason
	}
	f.ClockReason = "notice window"
	if o.pickedUp {
		f.ClockReason = "assist window"
	}
	if !o.pausedAt.IsZero() {
		f.ClockReason = "server wait, 4h cap"
	}
	wall := o.runtime.now()
	idleNow := wall
	if !o.pausedAt.IsZero() {
		idleNow = o.pausedAt
	}
	if o.holdLimitAtLocked(wall) <= o.deadline.Sub(idleNow) {
		f.ClockReason = "4h hold cap"
		if !o.nativeDeadline.IsZero() && !o.nativeDeadline.After(o.since.Add(admissioncontract.MaxHoldTTL)) {
			f.ClockReason = "native deadline"
		}
	}
	f.OpenBy = wall.Add(max(0, o.remainingAtLocked(wall)))
	// What a pickup grants: the assist window on the idle clock, within the cap.
	f.OpenedMS = f.RemainingMS
	if !o.pickedUp {
		f.OpenedMS = max(0, min(o.config.ttl, o.holdLimitAtLocked(wall)).Milliseconds())
	}
	f.Checking = o.pendingRerun != nil && o.pendingRerun.OperationID == id && o.pendingRerun.Generation == o.generation
	for _, result := range o.results {
		f.Results = append(f.Results, result)
	}
	slices.SortFunc(f.Results, func(a, b model.HoldResult) int { return cmp.Compare(a.Generation, b.Generation) })
	return f
}
func (o *holdOwner) runningReply(r holdRequest, f holdFrame) holdFrame {
	f.Type = "rerunning"
	f.Generation, f.OperationID = o.rerun.Generation, o.rerun.OperationID
	if r.Op != "status" && (r.Op != "rerun" || r.Generation != f.Generation || r.OperationID != f.OperationID) {
		f.Type = "closed"
	}
	return f
}
func (o *holdOwner) heldReply(r holdRequest, f holdFrame) holdFrame {
	if o.closed || o.closing && !o.capturedOperation(r.Op) || o.remainingLocked() <= 0 {
		f.Type, f.Reason = "closed", "hold expired"
		return f
	}
	if r.Generation != 0 && r.Generation != o.generation {
		f.Type, f.Reason = "refused", "hold generation changed"
		return f
	}
	f = o.pickupLocked(r, f)
	switch r.Op {
	case "offer", "pause", "unpause":
		if r.Op == "offer" {
			o.offerLocked()
		} else {
			o.waitLocked(r.Op == "pause")
		}
		f = o.statusFrame(r.OperationID)
		fallthrough
	case "status", "pickup":
		f.Type = "held"
		if len(o.results) > 0 {
			f.Reason = cmp.Or(f.Reason, "fix command failed")
		}
		if o.closing && o.rerunRefusal != nil {
			f.Refusal, f.Reason, f.Detail = o.rerunRefusal.Refusal, o.rerunRefusal.Reason, o.rerunRefusal.Detail
			f.Remedy = o.rerunRefusal.Remedy
		}
	}
	return f
}
func (o *holdOwner) startAuthored(ctx context.Context, request holdRequest) {
	o.mu.Lock()
	defer o.unlock()
	if o.closed {
		o.closeLocked()
		return
	}
	saveTerminalResult(o.runtime.root, o.terminalResultLocked())
	cmd, receipt, err := o.runtime.authoredCommand(o.runtime.command)
	if err != nil {
		o.completed <- holdCommandResult{request: request, code: 127, infrastructure: true}
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = o.runtime.streams.In, o.runtime.streams.Out, o.runtime.streams.Err
	cpuPath := o.runtime.cpuStatPath
	cpuStart, cpuKnown := readCPUStat(cpuPath)
	if err := cmd.Start(); err != nil {
		receipt.close()
		o.completed <- holdCommandResult{request: request, code: 127, infrastructure: true}
		return
	}
	receipt.parentStarted()
	o.active = cmd
	done := make(chan struct{})
	o.activeDone = done
	completion := o.runtime.commandResult(ctx, cmd, receipt)
	go func() {
		defer receipt.close()
		result := <-completion
		result.request, result.infrastructure = request, !receipt.started()
		result.cpu = commandCPUUsage(cpuPath, cpuStart, cpuKnown && !result.infrastructure && result.cleanupErr == nil && ctx.Err() == nil, result.duration)
		close(done)
		o.completed <- result
	}()
}
func (o *holdOwner) finishAuthored(ctx context.Context, result holdCommandResult) bool {
	o.mu.Lock()
	defer o.unlock()
	o.runtime.cpu = addCommandCPU(o.runtime.cpu, result.cpu)
	if o.abandonedLocked() {
		o.active, o.rerun = nil, nil
		return true
	}
	outcome := "failed"
	if result.code == 0 {
		outcome = "passed"
	}
	o.results[result.request.Generation] = model.HoldResult{Generation: result.request.Generation, OperationID: result.request.OperationID, Outcome: outcome, ExitCode: result.code}
	o.active, o.rerun = nil, nil
	o.originalExit = result.code
	o.commandDuration = result.duration
	o.config.patchOnly = o.config.patchOnly || result.timedOut
	expired := result.code != 0 && !o.closed && o.remainingLocked() <= 0
	if expired {
		o.endReason, o.outcome = o.statusFrame("").ClockReason, "expired"
	}
	if result.cleanupErr != nil {
		o.endReason = "timeout cleanup failed"
		o.closeLocked()
		return true
	}
	if result.code == 0 || result.infrastructure || o.closed || expired {
		o.closeLocked()
		return true
	}
	o.generation++
	o.heldSince = o.runtime.now()
	o.offeredAt = time.Time{}
	o.gitRestoreFailed = false
	saveTerminalResult(o.runtime.root, o.terminalResultLocked())
	o.publishStatusLocked(true)
	o.captureEntry(ctx)
	o.closing = false
	o.stopped = make(chan struct{})
	return false
}
func (o *holdOwner) end(signal os.Signal, reason string) int {
	o.mu.Lock()
	if o.endReason == "" {
		o.endReason = reason
		if o.rerun == nil && o.remainingLocked() <= 0 {
			o.endReason, o.outcome = o.statusFrame("").ClockReason, "expired"
		}
	}
	o.closeLocked()
	active, code := o.active, o.originalExit
	abandoned := o.abandonedLocked()
	if active != nil {
		_ = active.Process.Signal(signal)
	}
	o.unlock()
	if active != nil {
		result := <-o.completed
		if !abandoned {
			return result.code
		}
	}
	return code
}

func (o *holdOwner) releaseLocked(r holdRequest) holdFrame {
	if r.Generation != o.generation {
		return holdFrame{Type: "refused", Generation: o.generation, OperationID: r.OperationID, Reason: "hold generation changed"}
	}
	if o.rerun != nil {
		o.results[o.rerun.Generation] = model.HoldResult{Generation: o.rerun.Generation, OperationID: o.rerun.OperationID, Outcome: "abandoned"}
	}
	if o.endReason == "" {
		o.endReason = "hold released"
		o.goOn = r.OperationID == goOnOperation
	}
	o.closed = true
	o.stopLocked()
	if o.active != nil {
		_ = syscall.Kill(-o.active.Process.Pid, syscall.SIGKILL)
	}
	return holdFrame{Type: "closed", Generation: r.Generation, OperationID: r.OperationID}
}
func (o *holdOwner) awaitAuthored() {
	o.mu.Lock()
	done := o.activeDone
	o.unlock()
	if done != nil {
		<-done
	}
}
func (o *holdOwner) abandonedLocked() bool { return o.results[o.generation].Outcome == "abandoned" }
func (o *holdOwner) authoredExit() int     { o.mu.Lock(); defer o.unlock(); return o.originalExit }
func (o *holdOwner) capturedOperation(op string) bool {
	return o.captured && (privilegedHoldOp(op) || op == "status" || op == "release")
}
