package stateport

import (
	"strings"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

// CheckHoldSupersession requires an actual later push on the same repository/ref.
func CheckHoldSupersession(old, next Run) error {
	if old.Repo != next.Repo || old.Ref != next.Ref || !strings.HasPrefix(old.Ref, "refs/heads/") || next.Sequence <= old.Sequence || old.ObjectSHA == next.ObjectSHA || next.Origin.Trigger != model.TriggerBranch || next.Origin.Resumed() || next.Origin.RerunOf != "" {
		return publicerr.New(publicerr.Conflict, "newer push on same ref required", "Choose a later branch run on the same repository and ref.", nil)
	}
	return nil
}
