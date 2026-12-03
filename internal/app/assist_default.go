package app

import (
	"context"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
)

// resolveAssist is the admission boundary for every submission and inspection.
func (s *Submitter) resolveAssist(ctx context.Context, r Request, source Source, release bool) (bool, error) {
	requested := s.d.AssistDefault
	if r.Original != nil {
		requested = r.Original.Origin.AssistRequested
	}
	if r.Assist != nil {
		requested = *r.Assist
	}
	if !requested {
		return false, nil
	}
	eligible := r.Trigger == model.TriggerBranch && strings.HasPrefix(r.Ref.Name, "refs/heads/") && !release && !r.Release
	if eligible {
		branch, err := assistDefaultBranch(ctx, r, source)
		if err != nil {
			return false, err
		}
		eligible = branch != "" && r.Ref.Name != branch
	}
	if !eligible && r.Assist != nil {
		return false, refusal("assist_boundary", nil)
	}
	return eligible, nil
}

func assistDefaultBranch(ctx context.Context, r Request, source Source) (string, error) {
	head, err := source.Checkout(ctx, r.Repository, r.Ref)
	if err != nil || !strings.HasPrefix(head.DefaultBranch.Name, "refs/heads/") {
		if r.Assist == nil {
			return "", nil
		}
		return "", refusal("assist_default", err)
	}
	return head.DefaultBranch.Name, nil
}

func assistRequest(r Request, plan admissioncontract.Plan, offer bool) model.CIRequest {
	request := ciRequest(r)
	if offer && !slices.ContainsFunc(plan.Entries, func(e admissioncontract.PlanEntry) bool { return e.HoldArmed }) {
		request.Assist = new(false)
	}
	request.AssistDefault = offer && request.Assist != nil && *request.Assist
	return request
}

func (s *Submitter) defaultAssistOffer(r Request) bool {
	if r.Original != nil {
		return r.Original.Origin.AssistDefault
	}
	return r.Assist == nil && s.d.AssistDefault
}

func (s *Submitter) assistPreparation(offer bool) nativebinding.Preparation {
	p := s.d.Preparation
	p.AssistOptional = offer
	if offer {
		p.HoldTTL = s.d.AssistDefaultTTL
	}
	return p
}
