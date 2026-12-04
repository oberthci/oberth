package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func delegationKey(repo string) string { return "release-delegation:" + repo }

// access_allow is conditionally available at the transport; every other tuple
// still requires the installation administrator at the service boundary.
func (s *Service) accessActor(ctx context.Context, a actor.Actor, action string, kind string) (actor.Actor, error) {
	live, err := s.peopleAllow(ctx, a, action)
	if err != nil {
		return live, err
	}
	if action == "access_allow" && kind == string(stateport.GrantAudience) {
		return live, nil
	}
	if !apicontract.Admin.Allows(live) {
		return actor.Actor{}, refuse(installation)
	}
	return live, nil
}

func (s *Service) delegated(ctx context.Context, a actor.Actor, repo string, kind stateport.GrantKind) error {
	if s.c.People.Grants == nil || !a.CanTouchRepository(repo) {
		return refuse(forbidden)
	}
	snapshot, err := s.c.People.Grants.Grants(ctx, []string{repo})
	if err != nil {
		return err
	}
	for _, g := range snapshot.Grants {
		if g.Kind == kind && g.Repository == repo && g.Path == a.Identity && !g.Revoke && !g.Dismiss {
			return nil
		}
	}
	return refuse(forbidden)
}

func (s *Service) applyDelegatedAccess(ctx context.Context, c apicontract.Caller, g stateport.GrantChange, reason string) (apicontract.Grant, error) {
	if !g.Kind.DelegatesRelease() && apicontract.Admin.Allows(c.Actor) {
		return s.applyAccess(ctx, c, g, reason)
	}
	release, err := s.acquire(ctx, delegationKey(g.Repository))
	if err != nil {
		return apicontract.Grant{}, err
	}
	defer release()
	action := "access_allow"
	if g.Revoke {
		action = "access_revoke"
	}
	c.Actor, err = s.accessActor(ctx, c.Actor, action, string(g.Kind))
	if err != nil {
		return apicontract.Grant{}, err
	}
	if !apicontract.Admin.Allows(c.Actor) {
		err = s.firstReleaseIdentity(ctx, c.Actor, g)
		use := delegationUse{Actor: c.Actor, Repo: g.Repository, Operation: "access_allow", Reason: reason}
		if err = s.auditDelegation(ctx, use, err); err != nil {
			return apicontract.Grant{}, err
		}
	}
	return s.applyAccess(ctx, c, g, reason)
}

func (s *Service) firstReleaseIdentity(ctx context.Context, a actor.Actor, g stateport.GrantChange) error {
	if g.Kind != stateport.GrantAudience || g.Revoke || g.DefaultBranchOnly || !slices.Contains(s.c.People.ReleaseRoutes.Files(g.Repository), g.File) {
		return refuse(forbidden)
	}
	if _, err := s.resolveRepo(ctx, a, g.Repository); err != nil {
		return err
	}
	if err := s.delegated(ctx, a, g.Repository, stateport.GrantReleaseIdentity); err != nil {
		return err
	}
	if err := s.unprovisionedIdentityStep(ctx, g); err != nil {
		return err
	}
	return s.unreleasedRepository(ctx, g.Repository)
}

func (s *Service) unprovisionedIdentityStep(ctx context.Context, g stateport.GrantChange) error {
	snapshot, err := s.c.People.Grants.Grants(ctx, []string{g.Repository})
	if err != nil {
		return err
	}
	for _, old := range snapshot.Grants {
		if old.Kind == g.Kind && old.File == g.File && old.Step == g.Step {
			return delegationRefusal("Release identity already provisioned.")
		}
	}
	return nil
}

func (s *Service) unreleasedRepository(ctx context.Context, repo string) error {
	filter := stateport.RunFilter{Repositories: []string{repo}, Trigger: model.TriggerTag, Limit: stateport.RunPageLimit}
	for range 2 {
		rows, err := s.c.Runs.Runs(ctx, filter)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.Release && r.Status == stepmodel.RunPassed {
				return delegationRefusal("Repository already has a release.")
			}
			filter.Before = r.Sequence
		}
		if len(rows) < filter.Limit {
			return nil
		}
	}
	return delegationRefusal("Release history is not fully proven.")
}

func (s *Service) delegatedRerun(ctx context.Context, a actor.Actor, r stateport.Run) error {
	if err := s.delegated(ctx, a, r.Repo, stateport.GrantReleaseRerun); err != nil {
		return refuse(releaseRerunAdmin)
	}
	if !r.Release || r.Status != stepmodel.RunFailed || r.Failure == nil || r.Failure.Class != stepmodel.FailureInfrastructure {
		return delegationRefusal("Needs a failed infrastructure release.")
	}
	if !r.HasAdmission || !r.EvidenceComplete || !r.Admission.Plan.Exact || len(r.Admission.Plan.Entries) == 0 {
		return delegationRefusal("Publish progress is not fully proven.")
	}
	steps, err := s.c.Runs.Steps(ctx, r.ID)
	if err != nil {
		return err
	}
	return prePublish(r, steps)
}

// A frozen exact plan and a receipt for every entry are required. Credential
// use is an effect boundary too: a renamed publishing step cannot bypass it.
func prePublish(r stateport.Run, steps []stepmodel.RunStep) error {
	byPath := receiptIndex(steps)
	if byPath == nil {
		return delegationRefusal("Publish progress is not fully proven.")
	}
	boundary := false
	started := false
	for _, entry := range r.Admission.Plan.Entries {
		step, ok := byPath[entry.Path]
		if !ok || !exactReleaseEntry(entry) {
			return delegationRefusal("Publish progress is not fully proven.")
		}
		delete(byPath, entry.Path)
		ran := stepMayHaveRun(step)
		started = started || ran
		effect := publishBoundary(entry)
		boundary = boundary || effect
		if effect && ran {
			return delegationRefusal("Publish or credential step was reached.")
		}
	}
	if len(byPath) != 0 || started && !boundary {
		return delegationRefusal("Publish progress is not fully proven.")
	}
	return nil
}

func delegationRefusal(reason string) error {
	return publicerr.New(publicerr.Forbidden, reason, "Ask an administrator to review this repository's release evidence.", nil)
}

// Record authorization before effects. The normal run/grant mutation retains
// its own durable audit; refusals record only the public reason, never port errors.
type delegationUse struct {
	Actor                          actor.Actor
	Repo, RunID, Operation, Reason string
}

func (s *Service) auditDelegation(ctx context.Context, use delegationUse, refusal error) error {
	if s.c.People.Admin == nil {
		return refusal
	}
	outcome := "authorized"
	detail := ""
	if refusal != nil {
		outcome = "refused"
		detail = publicerr.Classify(refusal).Reason()
	}
	raw, _ := json.Marshal(map[string]string{"operation": use.Operation, "outcome": outcome, "run": use.RunID, "reason": detail})
	err := s.c.People.Admin.RecordAdministration(ctx, s.peopleAction(use.Actor, "delegation.used", use.Reason, use.Repo), model.AuditAction{Action: "delegation.used", ResourceType: "repository", ResourceID: use.Repo, Details: string(raw)})
	return errors.Join(refusal, err)
}

func rerunUse(a actor.Actor, r stateport.Run, reason string) delegationUse {
	return delegationUse{Actor: a, Repo: r.Repo, RunID: r.ID, Operation: "run_rerun", Reason: reason}
}

func (s *Service) startDelegatedRerun(ctx context.Context, request StartRequest) (apicontract.Receipt, error) {
	release, err := s.acquire(ctx, delegationKey(request.Request.Repo))
	if err != nil {
		return apicontract.Receipt{}, err
	}
	defer release()
	live, r, err := s.prepareAction(ctx, request.Request.Actor, runAction{ID: request.RerunOf}, "run_rerun")
	if err == nil {
		err = s.delegatedRerun(ctx, live, r)
	}
	use := delegationUse{Actor: request.Request.Actor, Repo: request.Request.Repo, RunID: request.RerunOf, Operation: "run_rerun", Reason: request.Reason}
	if err = s.auditDelegation(ctx, use, err); err != nil {
		return apicontract.Receipt{}, err
	}
	request.Request.Actor = live
	return s.c.Starter.StartRun(ctx, request)
}

func stepMayHaveRun(step stepmodel.RunStep) bool {
	return step.Started() || step.StartedAt != nil || step.AttemptCount > len(step.Attempts) || step.FinishedAt != nil && step.Status != stepmodel.StepSkipped
}
func publishBoundary(entry admissioncontract.PlanEntry) bool {
	return entry.CredentialIntent || entry.SecretRoute || strings.Contains(strings.ToLower(entry.Name+" "+entry.Path+" "+entry.Template), "publish")
}
func delegatedReleaseRerun(a actor.Actor, r stateport.Run) bool {
	return (r.Release || IsReleaseTag(r.Ref)) && !a.Admin
}
func (s *Service) rerunPolicy(ctx context.Context, a actor.Actor, r stateport.Run, reason string) error {
	if delegatedReleaseRerun(a, r) {
		if err := s.delegatedRerun(ctx, a, r); err != nil {
			return s.auditDelegation(ctx, rerunUse(a, r, reason), err)
		}
		return nil
	}
	return actionPolicy(a, r)
}

func exactReleaseEntry(entry admissioncontract.PlanEntry) bool {
	return !entry.Dynamic && !entry.FanOut
}
func receiptIndex(steps []stepmodel.RunStep) map[string]stepmodel.RunStep {
	out := make(map[string]stepmodel.RunStep, len(steps))
	for _, step := range steps {
		if _, duplicate := out[step.Path]; duplicate {
			return nil
		}
		out[step.Path] = step
	}
	return out
}
