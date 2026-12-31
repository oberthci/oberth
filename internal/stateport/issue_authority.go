package stateport

import (
	"strings"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

// CheckVerificationOptIn uses authenticated authorship. Imported names and
// editable owner labels confer no authority over another person's issue.
func (a Action) CheckVerificationOptIn(v model.Issue, p model.IssuePatch) error {
	if v.VerifyLive || p.VerifyLive == nil || !*p.VerifyLive {
		return nil
	}
	if a.Actor != "" && a.Caller.Identity == a.Actor && (a.Caller.Admin || v.Imported == nil && v.Author == a.Actor) {
		return nil
	}
	return publicerr.New(publicerr.Forbidden, "Only the creator or an administrator can enable verification.", "Ask the issue creator or an administrator to set verify_live.", nil)
}

// CheckIssueHead compares Git's observation with the current receive in the
// write transaction. Only ordinary links can safely skip the release lookup.
func (a Action) CheckIssueHead(issue model.Issue, head string) (bool, error) {
	ref := a.IssueHead
	if ref == nil && !issue.VerifyLive {
		return head != "", nil
	}
	matched := head != "" && ref != nil && ref.Repo == issue.Repo && ref.Ref == issue.Branch && ref.ObjectSHA == head
	if issue.VerifyLive && !matched {
		return false, publicerr.New(publicerr.InvalidTransition, "Cannot verify the branch head.", "Check the branch in Oberth and retry the link when Git and the received head agree.", nil)
	}
	return matched, nil
}

// CheckIssueClose allows an audited administrative disposition, never an
// assertion of verification. Delete and update have no such exception.
func (a Action) CheckIssueClose(v model.Issue) error {
	if !v.VerifyLive || v.State != model.IssueOpen || !a.installationAdmin() {
		return v.CheckManualClosure()
	}
	if strings.TrimSpace(a.Reason) == "" {
		return publicerr.New(publicerr.InvalidInput, "Administrative close needs a reason.", "Give the reason for closing without live verification.", nil)
	}
	return nil
}

// IssueCloseDetails distinguishes an administrative waiver from confirmation.
// The issue_append verification path never issues a waiver.
func (a Action) IssueCloseDetails(v model.Issue) map[string]string {
	details := map[string]string{"reason": a.Reason}
	if v.VerifyLive && v.State == model.IssueOpen {
		details["verification"] = "waived"
	}
	return details
}

func (a Action) CheckIssueDeletion(v model.Issue) error {
	if a.Caller.Identity == "" || a.Caller.Admin || v.Imported == nil && v.Author == a.Caller.Identity {
		return v.CheckManualClosure()
	}
	return publicerr.New(publicerr.Forbidden, "Only the creator or an administrator can delete this issue.", "Close the issue instead, or ask an administrator to delete it.", nil).WithCommand(publicerr.IssueDeleteCommand(v.ID))
}
