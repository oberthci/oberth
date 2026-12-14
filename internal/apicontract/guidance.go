package apicontract

// NewBranchRunCommand submits reviewed work without moving the default branch.
const NewBranchRunCommand = "git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1"

// PatchUncheckedReason qualifies a pass whose earlier steps did not check the patch.
const PatchUncheckedReason = "patch was not checked by every step"
