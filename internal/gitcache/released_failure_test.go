package gitcache

import (
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestNamedGitCacheFailuresKeepReleasedGuidance(t *testing.T) {
	cause := &gitport.UnavailableError{Op: "git", Cause: errors.New("private native diagnostic")}
	for _, tc := range []struct {
		name           string
		err            error
		code           publicerr.Code
		reason, remedy string
	}{
		{"rollback", &receiveRollbackError{cause}, publicerr.Unavailable, reasonRollback, remedyRollback},
		{"cleanup", &receiveCleanupPendingError{cause}, publicerr.Unavailable, reasonDeliveryPending, remedyReceiveCleanup},
		{"repair", &receiveRepairError{cause}, publicerr.Unavailable, reasonReceiveRepair, remedyReceiveRepair},
		{"forge refusal", forgeRefusal(reasonForgeRefused, gitport.ForgeOperatorRemedy, "origin/team/repo", cause), publicerr.Unavailable, reasonForgeRefused, gitport.ForgeOperatorRemedy},
		{"forge failure", forgeRefusal(reasonForgeFailed, remedyForgeFailed, "origin/team/repo", cause), publicerr.Unavailable, reasonForgeFailed, remedyForgeFailed},
		{"updating", forgeRefusal(reasonForgeSilent, remedyForgeSilent, "origin/team/repo", &gitport.FetchUnfinishedError{Cause: cause}), publicerr.Unavailable, gitport.FetchUnfinishedReason, gitport.FetchUnfinishedRemedy},
		{"push policy", &RefusalError{reason: "upstream refused push", remedy: remedyPublishRefused}, publicerr.InvalidInput, "upstream refused push", remedyPublishRefused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := publicerr.Classify(tc.err)
			if p.Code() != tc.code || p.Reason() != tc.reason || p.Remedy() != tc.remedy {
				t.Fatalf("got %s %q %q; want %s %q %q", p.Code(), p.Reason(), p.Remedy(), tc.code, tc.reason, tc.remedy)
			}
		})
	}
}
