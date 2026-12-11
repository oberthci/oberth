package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueExplicitLinkRespectsReceiveDeletion(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	old := deliveryRun(t, s, issueDeliveryRun{"released-before-deletion", "released", stepmodel.RunPassed})
	deliverIssueRun(t, s, old)
	now = now.Add(time.Hour)
	_, template := accepted(t, s, "deletion-template")
	q := template.Request.Clone()
	q.Ref = old.Ref
	q.ObjectSHA, q.CommitSHA = old.ObjectSHA, old.CommitSHA
	contracttest.IssueExplicitLinkRespectsReceiveDeletion(t, contracttest.IssueLinkFixture{Writer: s, Received: q, ReleasedIn: "v-" + old.ID, Reopen: func(t *testing.T) contracttest.IssueLinkPort {
		fresh, err := Open(t.Context(), s.path, s.options)
		requireOK(t, err)
		t.Cleanup(func() { requireOK(t, fresh.Close()) })
		return fresh
	}})
}
