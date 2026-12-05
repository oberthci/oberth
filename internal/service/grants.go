package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func grantInput(q apicontract.AccessAllowArgs) (stateport.GrantChange, error) {
	kind := stateport.GrantKind(q.Kind)
	if kind == "" {
		kind = stateport.GrantStorePath
	}
	if name, missing := apicontract.GrantArgumentProblem(string(kind), grantGiven(q)); name != "" {
		return stateport.GrantChange{}, grantArgument(name, missing)
	}
	g := stateport.GrantChange{Kind: kind, Repository: q.Repo, File: q.Workflow, Step: q.Step, Path: q.Secret, Tier: q.Tier, DefaultBranchOnly: q.DefaultBranchOnly}
	if err := grantCondition(g); err != nil {
		return g, err
	}
	switch kind {
	case stateport.GrantStorePath, stateport.GrantSecret, stateport.GrantConfigMap, stateport.GrantImagePull, stateport.GrantDevice, stateport.GrantAudience:
		if e := grantTuple(q, g); e != nil {
			return g, e
		}
		if kind == stateport.GrantAudience {
			g.Path = q.Audience
		}
	case stateport.GrantReleaseRerun, stateport.GrantReleaseIdentity:
		return delegationInput(q, g)
	case stateport.GrantSourcePin:
		g.Path = q.Producer
		return g, sourcePinProducer(q.Producer)
	case stateport.GrantPVC:
		g.Path = q.Claim
		if q.Tier != "ci" && q.Tier != "release" {
			return g, bad("tier")
		}
	default:
		return g, bad("kind")
	}
	return g, nil
}

// grantGiven reports which access selectors the request carries.
func grantGiven(q apicontract.AccessAllowArgs) func(string) bool {
	values := map[string]string{"repo": q.Repo, "workflow": q.Workflow, "step": q.Step, "secret": q.Secret, "audience": q.Audience, "claim": q.Claim, "tier": q.Tier, "producer": q.Producer, "identity": q.Identity}
	return func(name string) bool { return values[name] != "" }
}

// grantOutcome is what followed a grant change that was saved: incomplete
// means it was not applied (a revocation stays committed), unsynced means it
// was applied but its repository's schedules were not re-admitted.
type grantOutcome struct{ incomplete, unsynced bool }

// warning is the separate line a saved change shows, a reason and the remedy
// to repeat the administrator command; empty when all applied.
func (o grantOutcome) warning(repo string) string {
	switch {
	case o.incomplete:
		return warningAuthorityIncomplete + " " + warningAuthorityRetry
	case o.unsynced:
		return warningSchedulesPaused + " " + fmt.Sprintf(warningSchedulesRetry, repo)
	}
	return ""
}

// changeGrant succeeds or fails on its own work: saving and publishing the
// grant. The schedule reconciliation that follows is reported in the outcome.
func (s *Service) changeGrant(ctx context.Context, c apicontract.Caller, g stateport.GrantChange, reason string) (grantOutcome, error) {
	// Revocation commits its exact tuple even if another tuple prevents rebuild.
	// Publish's callback and the resulting generation are protected by C10's fence.
	if g.Revoke || g.Dismiss {
		snapshot, err := s.c.People.Grants.ChangeGrant(ctx, s.peopleAction(c.Actor, "authority.changed", reason, g.Repository), g, nil)
		if err != nil {
			return grantOutcome{}, err
		}
		unsynced, publishErr := s.c.People.Publication.Publish(ctx, g.Repository, func(context.Context) (stateport.AuthoritySnapshot, error) { return snapshot, nil })
		outcome := grantOutcome{incomplete: publishErr != nil, unsynced: unsynced != nil}
		if g.Revoke && g.Kind == stateport.GrantStorePath {
			if err := s.deleteSecret(ctx, c.Actor, g); err != nil {
				command := publicerr.AccessRevokeCommand(publicerr.Grant{Repo: g.Repository, File: g.File, Step: g.Step, Path: g.Path})
				return outcome, publicerr.Classify(err).WithCommand(command)
			}
		}
		return outcome, nil
	}
	unsynced, err := s.c.People.Publication.Publish(ctx, g.Repository, func(ctx context.Context) (stateport.AuthoritySnapshot, error) {
		if !c.Actor.Admin && g.Kind == stateport.GrantAudience {
			if err := s.unprovisionedIdentityStep(ctx, g); err != nil {
				return stateport.AuthoritySnapshot{}, err
			}
		}
		var validate func(stateport.AuthoritySnapshot) error
		if g.Kind == stateport.GrantSourcePin {
			validate = s.validateSourcePolicy
		}
		return s.c.People.Grants.ChangeGrant(ctx, s.peopleAction(c.Actor, "authority.changed", reason, g.Repository), g, validate)
	})
	return grantOutcome{unsynced: unsynced != nil}, err
}
func (s *Service) prepareAccess(ctx context.Context, c apicontract.Caller, q apicontract.AccessAllowArgs, revoke bool) (apicontract.Call[apicontract.Grant], error) {
	action := "access_allow"
	if revoke {
		action = "access_revoke"
	}
	a, e := s.accessActor(ctx, c.Actor, action, q.Kind)
	if e != nil {
		return nil, e
	}
	c.Actor = a
	r, e := s.resolveRepo(ctx, a, q.Repo)
	if e != nil {
		return nil, e
	}
	q.Repo = r.Canonical
	g, e := grantInput(q)
	if e != nil {
		return nil, e
	}
	g.Revoke = revoke
	if !revoke && g.DefaultBranchOnly && slices.Contains(s.c.People.ReleaseRoutes.Files(g.Repository), g.File) {
		return nil, conditionRefusal("release")
	}
	return bounded(func(ctx context.Context) (apicontract.Grant, error) {
		live, err := s.accessActor(ctx, c.Actor, action, q.Kind)
		if err != nil {
			return apicontract.Grant{}, err
		}
		liveCaller := c
		liveCaller.Actor = live
		return s.applyDelegatedAccess(ctx, liveCaller, g, q.Reason)
	}), nil
}
func (s *Service) applyAccess(ctx context.Context, c apicontract.Caller, g stateport.GrantChange, reason string) (apicontract.Grant, error) {
	outcome, err := s.changeAccess(ctx, c, g, reason)
	status := "approved"
	if g.Revoke {
		status = "revoked"
	}
	if outcome.incomplete {
		status = reasonAuthorityIncomplete
	}
	out := apicontract.Grant{ID: grantID(g), Repo: g.Repository, File: g.File, Step: g.Step, Path: g.Path, Status: status, DefaultBranchOnly: g.DefaultBranchOnly, Warning: outcome.warning(g.Repository)}
	if err == nil && !g.Revoke && g.Kind == stateport.GrantStorePath {
		s.grantPresence(ctx, g, &out)
	}
	return out, err
}

func grantID(g stateport.GrantChange) string {
	return string(g.Kind) + ":" + g.Repository + ":" + g.File + ":" + g.Step + ":" + g.Path + ":" + g.Tier
}
func (s *Service) PrepareAccessAllow(ctx context.Context, c apicontract.Caller, q apicontract.AccessAllowArgs) (apicontract.Call[apicontract.Grant], error) {
	return s.prepareAccess(ctx, c, q, false)
}
func (s *Service) PrepareAccessRevoke(ctx context.Context, c apicontract.Caller, q apicontract.AccessRevokeArgs) (apicontract.Call[apicontract.Receipt], error) {
	if q.GrantID != "" {
		return s.prepareRevokeID(ctx, c, q)
	}
	args := apicontract.AccessAllowArgs{Identity: q.Identity, Audience: q.Audience, Claim: q.Claim, Producer: q.Producer, Kind: q.Kind, Repo: q.Repo, Secret: q.Secret, Step: q.Step, Tier: q.Tier, Workflow: q.Workflow, Reason: q.Reason}
	call, e := s.prepareAccess(ctx, c, args, true)
	if e != nil {
		return nil, e
	}
	return func(ctx context.Context) (apicontract.Receipt, error) {
		g, err := call(ctx)
		return apicontract.Receipt{ID: g.ID, State: g.Status, Warning: g.Warning}, err
	}, nil
}
func (s *Service) PrepareAccessDismiss(ctx context.Context, c apicontract.Caller, q apicontract.AccessDismissArgs) (apicontract.Call[apicontract.Receipt], error) {
	a, e := s.peopleAllow(ctx, c.Actor, "access_dismiss")
	if e != nil {
		return nil, e
	}
	r, e := s.resolveRepo(ctx, a, q.Repo)
	if e != nil {
		return nil, e
	}
	g, e := grantInput(apicontract.AccessAllowArgs{Repo: r.Canonical, Secret: q.Secret, Workflow: q.Workflow, Step: q.Step})
	if e != nil {
		return nil, e
	}
	g.Dismiss = true
	c.Actor = a
	return bounded(func(ctx context.Context) (apicontract.Receipt, error) {
		outcome, err := s.changeGrant(ctx, c, g, q.Reason)
		if err != nil {
			return apicontract.Receipt{}, err
		}
		return apicontract.Receipt{ID: grantID(g), State: "dismissed", Warning: outcome.warning(g.Repository)}, nil
	}), nil
}
func (s *Service) grantPage(ctx context.Context, c apicontract.Caller, q apicontract.AccessListArgs, action string) (apicontract.Call[apicontract.GrantPage], error) {
	a, e := s.peopleAllow(ctx, c.Actor, action)
	if e != nil {
		return nil, e
	}
	scope, e := s.repositoryScope(ctx, a)
	if e != nil {
		return nil, e
	}
	if q.Repo != "" {
		r, err := s.resolveRepo(ctx, a, q.Repo)
		if err != nil {
			return nil, err
		}
		scope = []string{r.Canonical}
		q.Repo = r.Canonical
	}
	return bounded(func(ctx context.Context) (apicontract.GrantPage, error) {
		live, err := s.peopleAllow(ctx, a, action)
		if err != nil {
			return apicontract.GrantPage{}, err
		}
		liveScope, err := s.repositoryScope(ctx, live)
		if err != nil {
			return apicontract.GrantPage{}, err
		}
		if q.Repo != "" {
			if _, err := s.resolveRepo(ctx, live, q.Repo); err != nil {
				return apicontract.GrantPage{}, err
			}
			liveScope = scope
		}
		return s.readGrants(ctx, q, liveScope, action == "access_list" && live.Admin)
	}), nil
}

func (s *Service) readGrants(ctx context.Context, q apicontract.AccessListArgs, scope []string, presence bool) (apicontract.GrantPage, error) {
	v, err := s.c.People.Grants.Grants(ctx, scope)
	out := apicontract.GrantPage{Grants: []apicontract.Grant{}}
	if err != nil {
		return out, err
	}
	for _, g := range v.Grants {
		if !grantMatches(g, q) {
			continue
		}
		status := "approved"
		if g.Revoke {
			status = "revoked"
		}
		grant := apicontract.Grant{ID: grantID(g), Repo: g.Repository, File: g.File, Step: g.Step, Path: g.Path, Status: status, DefaultBranchOnly: g.DefaultBranchOnly}
		if presence && !g.Revoke && g.Kind == stateport.GrantStorePath {
			s.grantPresence(ctx, g, &grant)
		}
		out.Grants = append(out.Grants, grant)
	}
	return out, nil
}

func (s *Service) PrepareAccessList(ctx context.Context, c apicontract.Caller, q apicontract.AccessListArgs) (apicontract.Call[apicontract.GrantPage], error) {
	return s.grantPage(ctx, c, q, "access_list")
}
func (s *Service) PrepareAdminAccessList(ctx context.Context, c apicontract.Caller, _ apicontract.AdminAccessListArgs) (apicontract.Call[apicontract.GrantPage], error) {
	return s.grantPage(ctx, c, apicontract.AccessListArgs{Kind: string(stateport.GrantStorePath)}, "admin_access_list")
}
func (s *Service) capability(ctx context.Context, q apicontract.WorkflowCapabilityGrantArgsCapability) (apicontract.Capability, error) {
	v := apicontract.Capability{Namespace: q.Namespace, ServiceAccount: q.ServiceAccount, ResourceKinds: []apicontract.ResourceKind{}}
	for _, kind := range q.ResourceKinds {
		v.ResourceKinds = append(v.ResourceKinds, apicontract.ResourceKind{APIVersion: kind.ApiVersion, Kind: kind.Kind, Actions: append([]string{}, kind.Actions...)})
	}
	if err := s.c.People.Cluster.ValidateCapability(ctx, v); err != nil {
		return v, err
	}
	if s.c.People.Cluster.ServerNamespace(v.Namespace) {
		return v, bad("namespace")
	}
	for _, kind := range v.ResourceKinds {
		ok, err := s.c.People.Cluster.Namespaced(ctx, kind.APIVersion, kind.Kind)
		if err != nil {
			return v, err
		}
		if !ok {
			return v, bad("resource_kinds")
		}
	}
	return v, nil
}

// exactAuthorityPath rejects command or traversal syntax in names interpreted by
// the installation ports, rather than relying on a downstream shell to quote it.
func exactAuthorityPath(v string) bool {
	return v != "" && path.Clean(v) == v && !strings.ContainsAny(v, "\x00\r\n") && !strings.HasPrefix(v, "/")
}
func capabilityJSON(v apicontract.Capability) json.RawMessage { raw, _ := json.Marshal(v); return raw }

func grantMatches(g stateport.GrantChange, q apicontract.AccessListArgs) bool {
	if q.Kind != "" && q.Kind != string(g.Kind) {
		return false
	}
	if q.Claim != "" && q.Claim != g.Path {
		return false
	}
	if q.Tier != "" && q.Tier != g.Tier {
		return false
	}
	return !g.Dismiss && (!g.Revoke || q.Revoked)
}

// grantTuple checks the values of a workflow-step grant; each refusal names
// the access argument that carries the value.
func grantTuple(q apicontract.AccessAllowArgs, g stateport.GrantChange) error {
	key := workflowpolicy.GrantKey{Key: identityname.Key{Repository: g.Repository, File: g.File, Step: g.Step}, Path: g.Path}
	if g.Kind == stateport.GrantAudience {
		if q.Secret != "identity" {
			return bad("secret")
		}
		key.Audience = q.Audience
	}
	if err := key.Validate(); err != nil {
		var invalid *workflowpolicy.InvalidError
		if errors.As(err, &invalid) {
			return bad(map[string]string{"repo": "repo", "file": "workflow", "step": "step", "path": "secret", "audience": "audience"}[invalid.Path])
		}
		return err
	}
	return nil
}

func sourcePinProducer(producer string) error {
	if _, err := reponame.ParseRepository(producer); err != nil {
		return bad("producer")
	}
	return nil
}

func grantCondition(g stateport.GrantChange) error {
	if g.DefaultBranchOnly && g.Kind != stateport.GrantStorePath && g.Kind != stateport.GrantAudience {
		return grantArgument("default_branch_only", false)
	}
	return nil
}

func delegationInput(q apicontract.AccessAllowArgs, g stateport.GrantChange) (stateport.GrantChange, error) {
	g.Path = q.Identity
	if publicIdentity(q.Identity, nil) != nil {
		return g, bad("identity")
	}
	return g, nil
}
