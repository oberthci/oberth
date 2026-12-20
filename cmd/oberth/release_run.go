package main

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Release observes the tag's recorded run; other tags can share its commit.
func (s *flowSession) releaseRun(repo, tag string) (*stepmodel.RunSummary, error) {
	query := apicontract.RunListArgs{Repo: []string{repo}, Ref: "refs/tags/" + tag}
	for {
		var page apicontract.RunPage
		if err := s.invoke("run_list", query, &page); err != nil {
			return nil, err
		}
		for _, run := range page.Runs {
			if run.Trigger == model.TriggerTag {
				return s.waitFor(apicontract.WaitArgs{Repo: repo, ID: run.ID, Trigger: string(model.TriggerTag)})
			}
		}
		if page.NextCursor == "" {
			problem := flowError("release_unrun", nil)
			problem.Context = []string{"Used version: " + tag}
			return nil, problem
		}
		query.Before = page.NextCursor
	}
}
