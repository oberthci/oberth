package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/nativebinding"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

const (
	detailCancelledPromotion       = "Request a new promotion from the original passed run."
	reasonPromotionUnavailable     = "promotion record unavailable"
	reasonPromotionEvidenceInvalid = "promotion evidence invalid"
	warningAuthorityIncomplete     = "Authority application incomplete."
	warningAuthorityRetry          = "Retry the grant or revocation."
	remedyStaleLock                = "A run that ended still blocks this lock; restart the workflow controller to release it."
	warningSchedulesPaused         = "Saved; its schedules stay paused."
	warningSchedulesRetry          = "Repeat this command when no error shows in oberth schedule list --repo %s."
	reasonIssueUpdated             = "issue updated"
	reasonAuthorityIncomplete      = "authority application incomplete"
	reasonPubPending               = "publication pending"
	reasonPubAbandoned             = "publication abandoned"
	reasonPubMoved                 = "ref moved"
	reasonPubFailed                = "publication failed"
	reasonPubRetry                 = "publication retry deferred"
	reasonPubReceive               = "waiting for a pending receive"
	reasonPubDelivered             = "publication delivered"
	reasonReleased                 = "release published"
	reasonPromotePassed            = "promotion passed"
	reasonPromoteStart             = "promotion could not start"
	reasonPromoteMoved             = "target moved; retesting"
	reasonPromoteAgain             = "default branch moved; promote again"
	reasonRetestNotStarted         = "default branch moved; retest not started"
	reasonAssisted                 = "run is assisted"
	reasonResumed                  = "resumed; not evidence"
	reasonAssistedRun              = "assisted; not evidence"

	reasonHoldAbandon = "hold release requested"
	remedyHoldCommit  = "Push the fix without starting a run, then resume the current hold with the full commit."

	reasonQueued    = "waiting for execution"
	reasonRunning   = "run is running"
	reasonPassed    = "run passed"
	reasonFailed    = "run failed"
	reasonCancelled = "run cancelled"
	detailCancelled = "Push a new commit or request a rerun to run again."
	reasonUnknown   = "execution evidence unavailable"
	noticeNoCause   = "No known cause. Open the log."
	noticeNoLog     = "No cause and no log recorded."
	reasonParked    = "branch parked"
	reasonDeleted   = "deletion recorded"
	reasonPurged    = "logs purged"
	reasonRelease   = "release steps may run again"
	reasonEscalate  = "repeat cancel to skip exit handlers"
	reasonPartial   = "publication may be partial"
	reasonHeld      = "run is held"
)

type problem int

const (
	missing problem = iota
	invalid
	forbidden
	installation
	unavailable
	ambiguous
	moved
	active
	forceRequired
	promoteRequired
	archived
	publicationReceipt
	publicationEvidence
	publicationInterrupted
	promotionPolicyInvalid
	promotionForbidden
	promotionEvidence
	promotionConflict
	syncProtected
	holdInactive
	issueTooLarge
	backupRunning
	invitationRefused
	ciIssueManaged
	issueMissing
	runMissing
	invitationAddressChanged
	invitationAddressMismatch
	issueManyTooLarge
	repositoryRevocationPending
	unknownUpstreams
	issueUpstreamRequired
	promotionCurrent
	grantArgumentMissing
	grantArgumentUnused
	promotionHeadInvalid
	releaseRerunAdmin
	defaultHoldOwner
	holdStepMissing
	holdNotRequested
	terminalResumeRequired
	timelineUndated
	timelineTooLarge
)

type diagnostic struct {
	code           publicerr.Code
	reason, remedy string
}

func diagnostics() []diagnostic {
	return []diagnostic{
		{publicerr.NotFound, "The requested object was not found.", "Select a visible repository or run."},
		{publicerr.InvalidInput, "A named field is invalid.", "Correct the named field and retry."},
		{publicerr.Forbidden, "The caller is not authorized for this action.", "Use an authorized key for this repository."},
		{publicerr.Forbidden, "This action requires an installation administrator.", "Use an administrator key with no repository limit."},
		{publicerr.Unavailable, "A required service is unavailable.", "Ask the operator to restore the required service before repeating this operation."},
		{publicerr.Ambiguous, "The selector matches several objects.", "Use the full canonical repository or run ID."},
		{publicerr.Conflict, "The selected ref has moved.", "Push again or rerun the current head."},
		{publicerr.InvalidTransition, "The run does not allow this action.", "Wait for completion or select a failed or cancelled run."},
		{publicerr.InvalidInput, "This tag or release cancellation requires force.", "Set force to confirm that publication may be partial."},
		{publicerr.Forbidden, "Agent pushes cannot update the default branch.", "Use promote to move the exact tested commit to the default branch."},
		{publicerr.InvalidTransition, "The repository is archived.", "Ask an administrator to unarchive the repository."},
		{publicerr.Unavailable, "Publication receipt is unconfirmed.", "Read publication_list and retry the exact intent."},
		{publicerr.Forbidden, "This run cannot provide publication evidence.", "Use a passed unassisted run for the exact commit."},
		{publicerr.Unavailable, "Publication was interrupted.", "Wait for recovery or run publish_retry on this publication."},
		{publicerr.InvalidInput, "The fresh default-branch promotion policy is invalid.", "Fix .oberth/promotion.yaml on a branch, pass CI, and ask an administrator to promote that commit."},
		{publicerr.Forbidden, "This repository does not allow uplink promotion.", "Ask an administrator to promote it, or to enable uplinks_may_promote in the default-branch policy."},
		{publicerr.Forbidden, "Exact unassisted evidence is missing.", "Use a passed unassisted run for the exact commit."},
		{publicerr.Conflict, "The source conflicts with the current default branch.", "Resolve the conflicts on a branch, pass CI and promote its exact commit."},
		{publicerr.Forbidden, "Sync cannot publish this protected branch or run.", "Use promote for the default branch and release admission for tags."},
		{publicerr.InvalidTransition, "no active hold", "List holds; if none remain, read the run status."},
		{publicerr.InvalidInput, "The complete issue exceeds the response budget.", "Read issue_list metadata and request fewer complete issues."},
		{publicerr.Conflict, "backup already running", "Wait for the current backup stream to close."},
		{publicerr.Forbidden, "The invitation could not be redeemed.", "Ask the administrator for a new invitation."},
		{publicerr.InvalidTransition, "CI issues close when a later run passes.", "Pass a later scheduled or default-branch run, or ask an administrator to close it."},
		{publicerr.NotFound, "The requested issue was not found.", "Select a visible issue."},
		{publicerr.NotFound, "Run not found.", "List runs with oberth run list and select a visible run."},
		{publicerr.Forbidden, "The invitation address has changed.", "Ask the administrator to run oberth invite for a new invitation."},
		{publicerr.InvalidInput, "Invitation address must match the public address.", "Correct server_url in the selected profile's installation.json, then run oberth invite <upstream>."},
		{publicerr.InvalidInput, "The complete issue exceeds the combined response budget.", "Read issue %d by itself with issue_get or issue_get_many."},
		{publicerr.Unavailable, "Repository removal is waiting for grant revocation.", "Retry repository removal to finish applying the revoked grants."},
		{publicerr.InvalidInput, "Some upstream names are not registered.", "Register with repo add --upstream <name>; for issue import, map with --upstream <local>."},
		{publicerr.InvalidInput, "Choose one registered upstream.", "Use --upstream <name>; if none are listed, register a repository with repo add first."},
		{publicerr.InvalidTransition, "The default branch is already at this commit.", "Nothing to promote; push new work to a branch and promote its tested commit."},
		{publicerr.InvalidInput, "This grant kind needs the %s argument.", "Pass every argument the grant kind takes; oberth help access allow lists them."},
		{publicerr.InvalidInput, "This grant kind takes no %s argument.", "Drop that argument, or choose the grant kind it belongs to with kind."},
		{publicerr.InvalidInput, "The default branch head is not a readable branch.", "Check the repository's default branch on the forge, then retry the promotion."},
		{publicerr.Forbidden, "Release reruns need an administrator.", "Ask an administrator to rerun this release, or release the next version."},
		{publicerr.Forbidden, "Default holds require the pusher or an administrator.", "Ask the run's pusher or an installation administrator to inspect, resume, release or read its patch."},
		{publicerr.InvalidInput, "No hold matches the selected step.", "List the run's active holds and use a step name exactly as listed."},
		{publicerr.InvalidTransition, "assistance not requested", "Start a new run with -o oberth.assist=1 before using hold actions."},
		{publicerr.InvalidTransition, "failed run needs terminal resume", "Use the fix commit; omit step, from_step, pod UID, generation and note."},
		{publicerr.InvalidInput, "A dated milestone is required.", "Select a milestone with a due date."},
		{publicerr.InvalidInput, "The timeline exceeds 200 items.", "Open a child milestone or page through issue_list."},
	}
}
func issueReadAlone(id int64) *publicerr.Error {
	d := diagnostics()[issueManyTooLarge]
	return publicerr.New(d.code, d.reason, fmt.Sprintf(d.remedy, id), nil).
		WithNext(stepmodel.NextCall("issue_get", map[string]any{"id": id}))
}
func refuse(p problem) *publicerr.Error {
	d := diagnostics()[p]
	err := publicerr.New(d.code, d.reason, d.remedy, nil)
	switch p {
	case runMissing:
		err = err.WithNext(stepmodel.NextCall("run_list", map[string]any{}))
	case issueMissing:
		err = err.WithNext(stepmodel.NextCall("issue_list", map[string]any{}))
	}
	if p == publicationReceipt {
		err.Detail = "Next: publication_list for this repository; confirm the receipt before treating a release as published."
	}
	if p == promotionEvidence {
		err.Context = []string{"Required workflow: " + workflowpolicy.BuildFile}
		err.Detail = "Next: run_list for this repository and exact commit; pass fresh unassisted branch CI before calling promote."
	}
	return err
}

// archivedRepository carries the command that reactivates the caller's own repository.
func archivedRepository(repo string) error {
	return refuse(archived).WithCommand(publicerr.UnarchiveCommand(repo))
}

// uplinkPromotion carries the administrator's promotion of the exact requested
// commit, which the default-branch policy does not restrict.
func uplinkPromotion(repo, sha string) error {
	p := refuse(promotionForbidden)
	if validID(sha) {
		p = p.WithCommand(publicerr.PromoteCommand(repo, sha))
	}
	return p
}

// invalidPromotionPolicy carries the administrator's promotion of the exact
// requested commit, which may be the one that corrects the policy file.
func invalidPromotionPolicy(repo, sha string) error {
	p := refuse(promotionPolicyInvalid)
	if validID(sha) {
		p = p.WithCommand(publicerr.PromoteCommand(repo, sha))
	}
	return p
}

// grantArgument names the access argument a grant kind needs or refuses.
func grantArgument(name string, missing bool) error {
	d := diagnostics()[grantArgumentUnused]
	if missing {
		d = diagnostics()[grantArgumentMissing]
	}
	return publicerr.New(d.code, fmt.Sprintf(d.reason, name), d.remedy, nil)
}
func bad(field string) error {
	d := diagnostics()[invalid]
	e := publicerr.New(d.code, "Invalid field: "+field+".", d.remedy, nil)
	return e
}
func terminal(status stepmodel.RunStatus) bool {
	return status == stepmodel.RunPassed || status == stepmodel.RunFailed || status == stepmodel.RunCancelled
}

func isMissing(err error) bool {
	var p *publicerr.Error
	return errors.As(err, &p) && p.Code() == publicerr.NotFound
}

// view is a run's public summary. A resumed run says so in every state, and
// an assisted run is never shown as plainly passed.
func (s *Service) view(ctx context.Context, a actor.Actor, r stateport.Run) (stepmodel.RunSummary, error) {
	live, err := s.viewHolds(ctx, a, r)
	if err != nil {
		return stepmodel.RunSummary{}, err
	}
	return s.viewWithHolds(ctx, a, r, live)
}

func (s *Service) viewHolds(ctx context.Context, a actor.Actor, r stateport.Run) (holdSnapshot, error) {
	if !a.CanTouchRepository(r.Repo) {
		return holdSnapshot{}, refuse(forbidden)
	}
	var live holdSnapshot
	if !terminal(r.Status) {
		live.holds, live.err = s.liveHolds(ctx, r)
		if live.err == nil {
			live.err = s.presentHoldParticipants(ctx, r, live.holds)
		}
	}
	return live, nil
}

func (s *Service) viewWithHolds(ctx context.Context, a actor.Actor, r stateport.Run, live holdSnapshot) (stepmodel.RunSummary, error) {
	if !a.CanTouchRepository(r.Repo) {
		return stepmodel.RunSummary{}, refuse(forbidden)
	}
	r = r.Clone()
	bindNativeReferences(&r)
	return s.boundViewWithHolds(ctx, a, r, runRecordOptions{holds: &live})
}

func (s *Service) boundViewWithHolds(ctx context.Context, a actor.Actor, r stateport.Run, options runRecordOptions) (stepmodel.RunSummary, error) {
	live := *options.holds
	v := summary(r.RunSummary, a.Admin, r.Origin.NativeUID())
	s.projectResourceWait(&v, s.c.Now())
	if r.Status == stepmodel.RunRunning && stepmodel.NativeWait(v.DisplayReason) {
		v.Detail = strings.TrimSpace(v.Detail + "\n" + nativeWaitingDetail(r))
	}
	projectHoldSummary(&v, r.Steps, live)
	qualifyRunSteps(&v, r, options.full)
	if err := s.publicCancellation(ctx, r, &v); err != nil {
		return stepmodel.RunSummary{}, err
	}
	if err := s.assistSummary(ctx, r, &v, options.detail); err != nil {
		return stepmodel.RunSummary{}, err
	}
	evidenceReason(&v, r.Origin)
	if r.Origin.Resumed() {
		v.Detail = resumeDetail(r, v.Detail)
	}
	v.Detail = holdReportDetail(v.Detail, r.Diagnostic)
	origin, err := s.patchPasses(ctx, r)
	if err != nil {
		return stepmodel.RunSummary{}, err
	}
	qualifyPatchPasses(&v, origin, options.full)
	permissions := s.nextAuthority(ctx, a, r, v)
	v.Next = runNext(r, v, live, permissions)
	v.Detail = patchAvailabilityDetail(v.Detail, permissions.savedPatchReason)
	return v, nil
}

func qualifyRunSteps(v *stepmodel.RunSummary, r stateport.Run, full bool) {
	for i := range v.Steps {
		if !full {
			v.Steps[i].Report = nil
		}
		for _, e := range r.Admission.Plan.Entries {
			if e.Path != v.Steps[i].Path {
				continue
			}
			v.Steps[i] = stateport.WithheldStepReason(v.Steps[i], e.CredentialReason)
			if e.HoldArmed && e.HoldPatchOnly != "" {
				v.Steps[i].Detail = strings.TrimSpace(v.Steps[i].Detail + "\narmed: patch-only")
			}
		}
	}
}

func evidenceReason(v *stepmodel.RunSummary, o model.RunOrigin) {
	if reason := notEvidence(o, v.Status); reason != "" {
		v.DisplayReason = reason
	}
}

// Explain ineligible passes without hiding the cause of an unsuccessful build.
func notEvidence(o model.RunOrigin, status stepmodel.RunStatus) string {
	switch {
	case o.Resumed():
		return reasonResumed
	case o.HasAssistance() && status == stepmodel.RunPassed:
		return reasonAssistedRun
	case o.ReviewOnly && status == stepmodel.RunPassed:
		return "review only"
	}
	return ""
}

// summary keeps reasons that add information beyond the status; detail stays whole.
func summary(r stepmodel.RunSummary, admin bool, workflowUID string) stepmodel.RunSummary {
	v := r.Clone()
	projectNativeSummary(&v, admin, workflowUID)
	if v.DisplayReason == string(v.Status) || (v.Status != stepmodel.RunQueued && v.DisplayReason == runReason(v.Status)) {
		v.DisplayReason = ""
	}
	return v
}

func runReason(status stepmodel.RunStatus) string {
	switch status {
	case stepmodel.RunQueued:
		return reasonQueued
	case stepmodel.RunRunning:
		return reasonRunning
	case stepmodel.RunPassed:
		return reasonPassed
	case stepmodel.RunFailed:
		return reasonFailed
	case stepmodel.RunCancelled:
		return reasonCancelled
	}
	return reasonUnknown
}

func resumeDetail(r stateport.Run, detail string) string {
	var plan nativebinding.ResumePlan
	_ = json.Unmarshal(r.Origin.ResumePlan, &plan)
	commit := ""
	if r.CommitSHA != nil {
		commit = *r.CommitSHA
		if len(commit) > 8 {
			commit = commit[:8]
		}
	}
	text := fmt.Sprintf("from %s at %s; %s; %d steps carried", r.Origin.ResumedFrom, commit, plan.Mode(), len(plan.Carried))
	if len(plan.SecretSteps) > 0 {
		text += "; secret steps on F after carried steps: " + strings.Join(plan.SecretSteps, ", ")
	}
	if detail != "" {
		text += "; " + detail
	}
	return text
}

func nativeWaitingDetail(r stateport.Run) string {
	for _, step := range r.Steps {
		if step.DisplayReason == r.DisplayReason && step.Name != "" {
			return "Step " + strconv.Quote(step.Name) + " is waiting; other work may continue."
		}
	}
	return "A step is waiting; other work may continue."
}

func patchAvailabilityDetail(detail, reason string) string {
	if reason == "" {
		return detail
	}
	return strings.TrimSpace(detail + "\n" + reason)
}
