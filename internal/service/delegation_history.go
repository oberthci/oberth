package service

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Compare the canonical recipe as data. Never execute or parse it as a shell command.
func (s *Service) pendingReleaseIdentity(ctx context.Context, a actor.Actor, repo stateport.Repository, g stateport.GrantChange) error {
	if s.c.People.PendingGrants == nil {
		return refuse(unavailable)
	}
	findings, err := s.c.People.PendingGrants(ctx, a, repo)
	if err != nil {
		return err
	}
	want := publicerr.AccessAllowCommand("identity", publicerr.Grant{Repo: g.Repository, File: g.File, Step: g.Step, Path: "identity", Audience: g.Path})
	for _, f := range findings {
		if f.Installation && !f.Advisory && f.Code == "grant" && f.Command == want {
			return nil
		}
	}
	return delegationRefusal("Identity must confirm a pending release request.")
}

func (s *Service) unreleasedRepository(ctx context.Context, repo string) error {
	filter := stateport.RunFilter{Repositories: []string{repo}, Limit: stateport.RunPageLimit}
	return s.releaseHistory(ctx, filter, func(row stateport.Run) error {
		r, err := s.c.Runs.Run(ctx, row.ID)
		if err != nil {
			return err
		}
		release := r.Release || IsReleaseTag(r.Ref) || slices.Contains(s.c.People.ReleaseRoutes.Files(repo), r.Admission.SelectedFile)
		if !release && !slices.ContainsFunc(r.Admission.Plan.Entries, namedPublish) {
			return nil
		}
		if release && r.Status == stepmodel.RunPassed {
			return delegationRefusal("Repository already has a release.")
		}
		return s.historicalPrePublish(ctx, r)
	})
}

func (s *Service) unpublishedRef(ctx context.Context, original stateport.Run) error {
	filter := stateport.RunFilter{Repositories: []string{original.Repo}, Ref: original.Ref, Limit: stateport.RunPageLimit}
	// Infrastructure failures keep their uncapped #1998 path; the one-per-tag cap bounds other failures.
	capped := original.Failure == nil || original.Failure.Class != stepmodel.FailureInfrastructure
	first := true
	err := s.releaseHistory(ctx, filter, func(row stateport.Run) error {
		if first && row.ID != original.ID {
			return delegationRefusal("Rerun the latest release run.")
		}
		first = false
		if err := s.delegatedRerunAllowance(ctx, row, capped); err != nil {
			return err
		}
		return s.historicalPrePublish(ctx, row)
	})
	if err == nil && first {
		return delegationRefusal("Release history is not fully proven.")
	}
	return err
}

func (s *Service) delegatedRerunAllowance(ctx context.Context, row stateport.Run, capped bool) error {
	if row.Origin.RerunOf == "" {
		return nil
	}
	r, err := s.c.Runs.Run(ctx, row.ID)
	if err != nil {
		return err
	}
	if r.RerunAdmin == nil {
		return delegationRefusal("Rerun authority unknown; ask an admin.")
	}
	if !capped || *r.RerunAdmin {
		return nil
	}
	parent, err := s.c.Runs.Run(ctx, r.Origin.RerunOf)
	if err != nil {
		return err
	}
	if parent.Failure == nil || parent.Failure.Class != stepmodel.FailureInfrastructure {
		return delegationRefusal("Delegated rerun used; ask an admin.")
	}
	return nil
}

// List rows omit admissions. Load the complete evidence for every earlier run,
// including failed and cancelled runs, before treating the ref as unpublished.
func (s *Service) historicalPrePublish(ctx context.Context, row stateport.Run) error {
	if row.Status == stepmodel.RunRunning || row.Status == stepmodel.RunQueued {
		return delegationRefusal("Release history contains an active run.")
	}
	if !row.HasAdmission {
		return nil // Rejected admissions cannot execute any steps.
	}
	r, err := s.c.Runs.Run(ctx, row.ID)
	if err != nil {
		return err
	}
	if !r.EvidenceComplete || !r.Admission.Plan.Exact || len(r.Admission.Plan.Entries) == 0 {
		return delegationRefusal("Publish progress is not fully proven.")
	}
	steps, err := s.c.Runs.Steps(ctx, r.ID)
	if err != nil {
		return err
	}
	return prePublish(r, steps)
}

func (s *Service) releaseHistory(ctx context.Context, filter stateport.RunFilter, visit func(stateport.Run) error) error {
	for range 2 {
		rows, err := s.c.Runs.Runs(ctx, filter)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := visit(row); err != nil {
				return err
			}
			filter.Before = row.Sequence
		}
		if len(rows) < filter.Limit {
			return nil
		}
	}
	return delegationRefusal("Release history is not fully proven.")
}
