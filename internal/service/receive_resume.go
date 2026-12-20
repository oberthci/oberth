package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// pushResume runs after the receive moves the ref. Unlike selection for
// evidence, the latest branch run includes assisted successors.
func (s *Service) pushResume(ctx context.Context, q model.CIRequest) (*stateport.Run, string) {
	if !strings.HasPrefix(q.Ref, "refs/heads/") {
		return nil, "branch required; full run"
	}
	branch, err := s.c.Source.DefaultBranch(ctx, q.Repo)
	if err != nil {
		return nil, "resume unavailable; full run"
	}
	if branch == q.Ref {
		return nil, "default branch; full run"
	}
	latest, err := s.latestBranchRun(ctx, q.Repo, q.Ref)
	if err != nil {
		return nil, "resume unavailable; full run"
	}
	switch latest.Status {
	case stepmodel.RunRunning:
		return nil, "latest run still running; full run"
	case stepmodel.RunQueued:
		return nil, "latest run still queued; full run"
	case stepmodel.RunCancelled:
		return nil, "latest run cancelled; full run"
	}
	if latest.Status != stepmodel.RunFailed {
		return nil, "no failed latest run; full run"
	}
	r, err := s.c.Runs.Run(ctx, latest.ID)
	if err != nil {
		return nil, "resume unavailable; full run"
	}
	return s.resumePushAtHead(ctx, q, r)
}

func (s *Service) resumePushAtHead(ctx context.Context, q model.CIRequest, r stateport.Run) (*stateport.Run, string) {
	if !pushResumeCandidate(q.Actor, r) {
		return nil, "run cannot resume; full run"
	}
	available, finishing := s.resumeAvailability(ctx, r)
	if finishing > 0 {
		return nil, fmt.Sprintf("run is still finishing; this push runs in full (a resume is possible in about %d s)", finishing)
	}
	if !available {
		return nil, "run cannot resume; full run"
	}
	if s.resumeHead(ctx, r, *q.CommitSHA) != nil {
		return nil, "fix cannot resume; full run"
	}
	return &r, ""
}

// Push selection and terminal run_resume require the latest branch run.
// Advice uses the same durable eligibility without starting work.
func pushResumeCandidate(a actor.Actor, r stateport.Run) bool {
	return resumableBranch(r) && r.HasAdmission && r.Failed > 0 && resumePolicy(a, r) == nil
}

// resumeAvailability reads the recorded fact. Without one, it returns the
// seconds until collection is expected to release the run (0: no estimate).
func (s *Service) resumeAvailability(ctx context.Context, r stateport.Run) (bool, int64) {
	fact := r.Origin.ResumeAvailability
	if fact.UID != "" {
		return fact.Allows(r.Origin.NativeUID(), s.c.Now()), 0
	}
	if r.Origin.NativeUID() != "" && s.c.ResumeCollectionDelay != nil {
		if delay, ok := s.c.ResumeCollectionDelay(ctx, r); ok {
			return false, int64((delay + time.Second - 1) / time.Second)
		}
	}
	return false, 0
}
