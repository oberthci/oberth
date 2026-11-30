package argojob

import (
	"cmp"
	"os"
	"os/exec"
	"slices"

	"github.com/oberthci/oberth/internal/model"
)

func (o *holdOwner) replyLocked(r holdRequest) holdFrame {
	f := holdFrame{Generation: o.generation, OperationID: r.OperationID}
	switch {
	case !validHoldRequest(r):
		f.Type, f.Reason = "refused", "invalid request"
	case r.UID != o.config.uid || o.config.uid == "":
		f.Type, f.Reason = "refused", "Pod UID mismatch"
	default:
		return o.receiptLocked(r)
	}
	return f
}
func (o *holdOwner) receiptLocked(r holdRequest) holdFrame {
	if result, ok := o.results[r.Generation]; ok && result.OperationID == r.OperationID && (r.Op == "rerun" || r.Op == "status") {
		return holdFrame{Type: "result", Generation: result.Generation, OperationID: result.OperationID, Code: result.ExitCode, Results: []model.HoldResult{result}}
	}
	f := o.statusFrame(r.OperationID)
	if o.rerun != nil {
		return o.runningReply(r, f)
	}
	return o.heldReply(r, f)
}
func (o *holdOwner) statusFrame(id string) holdFrame {
	f := holdFrame{Generation: o.generation, OperationID: id, HeldSince: o.since, TTL: int64(o.config.ttl.Seconds()), RemainingMS: max(0, o.deadline.Sub(o.runtime.now()).Milliseconds()), OriginalExit: o.originalExit}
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
	if o.closed || o.closing || !o.runtime.now().Before(o.deadline) {
		f.Type, f.Reason = "closed", "hold expired"
		return f
	}
	if r.Generation != 0 && r.Generation != o.generation {
		f.Type, f.Reason = "refused", "hold generation changed"
		return f
	}
	if r.Op == "status" {
		f.Type = "held"
		if len(o.results) > 0 {
			f.Reason = "fix command failed"
		}
	}
	return f
}
func (o *holdOwner) startAuthored(request holdRequest) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || !o.runtime.now().Before(o.deadline) {
		o.closeLocked()
		return
	}
	cmd := exec.Command(o.runtime.command[0], o.runtime.command[1:]...)
	cmd.Dir, cmd.Env = o.runtime.cwd, o.runtime.commandEnv
	cmd.Stdin, cmd.Stdout, cmd.Stderr = o.runtime.streams.In, o.runtime.streams.Out, o.runtime.streams.Err
	if err := cmd.Start(); err != nil {
		o.completed <- holdCommandResult{request: request, code: 127}
		return
	}
	o.active = cmd
	go func() { o.completed <- holdCommandResult{request: request, code: commandStatus(cmd.Wait())} }()
}
func (o *holdOwner) finishAuthored(result holdCommandResult) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	outcome := "failed"
	if result.code == 0 {
		outcome = "passed"
	}
	o.results[result.request.Generation] = model.HoldResult{Generation: result.request.Generation, OperationID: result.request.OperationID, Outcome: outcome, ExitCode: result.code}
	o.active, o.rerun = nil, nil
	o.originalExit = result.code
	if result.code == 0 || o.closed || !o.runtime.now().Before(o.deadline) {
		o.closeLocked()
		return true
	}
	o.generation++
	o.closing = false
	o.stopped = make(chan struct{})
	return false
}
func (o *holdOwner) end(signal os.Signal) int {
	o.mu.Lock()
	o.closeLocked()
	active, code := o.active, o.originalExit
	if active != nil {
		_ = active.Process.Signal(signal)
	}
	o.mu.Unlock()
	if active != nil {
		result := <-o.completed
		return result.code
	}
	return code
}
