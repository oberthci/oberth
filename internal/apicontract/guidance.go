package apicontract

// NewBranchRunCommand submits reviewed work without moving the default branch.
const NewBranchRunCommand = "git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1"

// WaitTimeoutGuidance is shared by wait tool descriptions and timeout answers.
const WaitTimeoutGuidance = "timed_out:true: call again with returned cursors."

// TimeoutGuidance uses the declaration's continuation contract on every surface.
func (m Metadata) TimeoutGuidance() string {
	if m.WaitCursors {
		return WaitTimeoutGuidance
	}
	return "timed_out:true: call again."
}

// PatchUncheckedReason is the existing wire qualification for an unchecked patch.
const PatchUncheckedReason = "passed before patch; not predictive"

// HumanReason translates wire qualification only when presenting it to a person.
func HumanReason(reason string) string {
	if reason == PatchUncheckedReason {
		return "assisted; not every step checked"
	}
	return reason
}

// BlockingWaitDefaultSeconds is the foreground wait limit when none is requested.
const BlockingWaitDefaultSeconds = 240
