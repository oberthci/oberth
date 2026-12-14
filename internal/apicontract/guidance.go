package apicontract

// NewBranchRunCommand submits reviewed work without moving the default branch.
const NewBranchRunCommand = "git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1"

// PatchUncheckedReason is the existing wire qualification for an unchecked patch.
const PatchUncheckedReason = "passed before patch; not predictive"

// HumanReason translates wire qualification only when presenting it to a person.
func HumanReason(reason string) string {
	if reason == PatchUncheckedReason {
		return "assisted; patch was not checked by every step"
	}
	return reason
}
