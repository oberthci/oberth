package service

import (
	"context"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/reponame"
	"slices"
	"strings"
)

// Views supplies the HTTP reads through the same authority and log owners as tools.
func (s *Service) Views() apicontract.Views {
	return apicontract.Views{
		Counts: bindTool(s.prepareCounts), Issues: bindTool(s.PrepareIssueList), Containers: bindTool(s.prepareContainers), ContainerLog: bindTool(s.prepareContainerLog),
	}
}
func (s *Service) prepareCounts(ctx context.Context, c apicontract.Caller, q apicontract.UpstreamViewArgs) (apicontract.Call[apicontract.RunCounts], error) {
	a, err := s.allow(ctx, c.Actor, "run_list")
	if err != nil {
		return nil, err
	}
	scope, err := s.countsScope(ctx, a, q)
	if err != nil {
		return nil, err
	}
	f, err := runCountFilter(scope, q)
	if err != nil {
		return nil, err
	}
	if q.Since == "" && q.Until == "" && !q.ByRepo && !q.Held && q.Repo == "" && q.Ref == "" {
		return bounded(func(ctx context.Context) (apicontract.RunCounts, error) { return s.countRuns(ctx, scope) }), nil
	}
	return bounded(func(ctx context.Context) (apicontract.RunCounts, error) { return s.groupedRunCounts(ctx, f, q) }), nil
}

// nil is All; an allocated empty selection is None. Unknown names can only
// narrow the authorized scope, never extend it.
func selectedUpstreams(raw *string) ([]string, error) {
	if raw == nil || *raw == "*" {
		return nil, nil
	}
	selected := []string{}
	if *raw != "" {
		selected = strings.Split(*raw, ",")
	}
	for _, name := range selected {
		if reponame.ValidateUpstreamName(name) != nil {
			return nil, bad("upstreams")
		}
	}
	slices.Sort(selected)
	return slices.Compact(selected), nil
}
func (s *Service) countRuns(ctx context.Context, scope []string) (apicontract.RunCounts, error) {
	counts, err := s.c.Runs.RunCounts(ctx, scope)
	return runCountValues(counts), err
}

func (s *Service) prepareContainers(ctx context.Context, c apicontract.Caller, q apicontract.IDArgs) (apicontract.Call[apicontract.ContainerPage], error) {
	call, err := s.PrepareRunLogs(ctx, c, apicontract.RunLogsArgs{ID: q.ID, Containers: true})
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) (apicontract.ContainerPage, error) {
		result, err := call(ctx)
		containers := result.Containers
		if containers == nil {
			containers = []apicontract.Container{}
		}
		return apicontract.ContainerPage{Containers: containers}, err
	}, nil
}
func (s *Service) prepareContainerLog(ctx context.Context, c apicontract.Caller, q apicontract.ContainerArgs) (apicontract.Call[apicontract.LogResult], error) {
	return s.PrepareRunLogs(ctx, c, apicontract.RunLogsArgs{ID: q.ID, NodeID: q.NodeID, Container: q.Container, Raw: q.Raw, Pattern: q.Pattern, Context: q.Context, Offset: q.Offset, ByteOffset: q.ByteOffset, Limit: q.Limit, Tail: q.Tail})
}

func (s *Service) countsScope(ctx context.Context, a actor.Actor, q apicontract.UpstreamViewArgs) ([]string, error) {
	scope, err := s.repositoryScope(ctx, a)
	if err != nil {
		return nil, err
	}
	selected, err := selectedUpstreams(q.Upstreams)
	if err != nil {
		return nil, err
	}
	if selected != nil {
		names := []string{}
		if len(selected) > 0 {
			names, err = s.c.Catalog.RepositoryScope(ctx, selected)
			if err != nil {
				return nil, err
			}
		}
		scope = within(scope, names)
	}
	if q.Repo != "" {
		repo, err := s.resolveRepo(ctx, a, q.Repo)
		if err != nil {
			return nil, err
		}
		if scope == nil || slices.Contains(scope, repo.Canonical) {
			scope = []string{repo.Canonical}
		} else {
			scope = []string{}
		}
	}
	return scope, nil
}
