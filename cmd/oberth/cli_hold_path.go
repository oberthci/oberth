package main

import (
	"encoding/json"
	"fmt"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func cliWaitTimeout(d apicontract.Definition, input json.RawMessage) (string, int) {
	name, seconds := apicontract.TimeoutSeconds(d, input)
	if d.Name == "run_wait" {
		var q apicontract.RunWaitArgs
		_ = json.Unmarshal(input, &q)
		if q.TimeoutS == 0 {
			seconds = apicontract.BlockingWaitDefaultSeconds
		}
	}
	return name, seconds
}

func (s *flowSession) heldLogNext(id, path string) error {
	var record apicontract.RunRecord
	_ = json.Unmarshal(s.last, &record)
	for _, hold := range record.Holds {
		if record.ID == id && hold.Step == path && hold.PatchOnly {
			return s.showNext(heldPatchCommand(id, path, record.Holds))
		}
	}
	return s.showNext(fmt.Sprintf("oberth run hold exec %s --step %s --argv %s", commandWord(id), commandWord(path), commandWord(`["pwd"]`)))
}

func (s *flowSession) holdRepairNext(tool string, data, input json.RawMessage) error {
	switch tool {
	case "run_hold_exec":
		var q apicontract.RunHoldExecArgs
		if err := json.Unmarshal(input, &q); err != nil {
			return err
		}
		var page apicontract.HoldPage
		if err := s.invoke("run_hold_list", apicontract.RunHoldListArgs{ID: q.ID}, &page); err != nil {
			return s.showNext("oberth run hold list " + commandWord(q.ID))
		}
		return s.showNext(heldPatchCommand(q.ID, q.Step, page.Holds))
	case "run_patch":
		var q apicontract.RunPatchArgs
		var patch apicontract.RunPatch
		if err := json.Unmarshal(input, &q); err != nil {
			return err
		}
		if err := json.Unmarshal(data, &patch); err != nil {
			return err
		}
		if !patch.Available {
			return nil
		}
		// Patches are raw bytes and need not end in a newline.
		if _, err := fmt.Fprintln(s.app.out); err != nil {
			return err
		}
		if patch.NextByteOffset != nil {
			return renderNext(s.app.out, fmt.Sprintf("%s --sha256 %s --byte-offset %d --max-bytes %d", holdPatchCommand(q.ID, q.Step), commandWord(patch.SHA256), *patch.NextByteOffset, q.MaxBytes))
		}
		return renderNext(s.app.out, "oberth run hold list "+commandWord(q.ID))
	}
	return nil
}

// A single live hold can preview the combined patch even without a contribution.
// Multiple holds require a step selector at the native patch boundary.
func heldPatchCommand(id, step string, holds []model.LiveHold) string {
	if len(holds) <= 1 {
		step = ""
	}
	return holdPatchCommand(id, step)
}

func holdPatchCommand(id, step string) string {
	command := "oberth run patch " + commandWord(id)
	if step != "" {
		command += " --step " + commandWord(step)
	}
	return command
}

func defaultWaitEndOnly(until string, result apicontract.WaitResult) bool {
	return until == "" && len(result.HoldEnds) > 0 && len(result.HeldNotices) == 0 && len(result.HoldRefusals) == 0 && result.Run != nil && result.Run.Status == stepmodel.RunRunning
}

func (a application) nextTimedOutWait(q apicontract.RunWaitArgs, result apicontract.WaitResult) error {
	if !result.TimedOut || result.HasHoldNotice() {
		return nil
	}
	command := "oberth run wait " + commandWord(q.ID)
	if q.Until != "" {
		command += " --until " + commandWord(q.Until)
	}
	if q.TimeoutS > 0 {
		command += fmt.Sprintf(" --timeout-s %d", q.TimeoutS)
	}
	if q.Until == "held" {
		keys, _ := json.Marshal(result.HoldContinuation(q.AfterHolds))
		command += " --after-holds " + commandWord(string(keys))
	}
	if result.HoldEndCursor > 0 {
		command += fmt.Sprintf(" --hold-end-cursor %d", result.HoldEndCursor)
	}
	return renderNext(a.out, command)
}
