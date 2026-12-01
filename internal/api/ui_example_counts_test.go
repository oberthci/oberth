package api_test

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"strings"
)

func exampleRunCounts(runs []apicontract.RunRecord) apicontract.HandlerFunc[apicontract.UpstreamViewArgs, apicontract.RunCounts] {
	return func(_ context.Context, _ apicontract.Caller, q apicontract.UpstreamViewArgs) (apicontract.Call[apicontract.RunCounts], error) {
		return func(context.Context) (apicontract.RunCounts, error) {
			if q.Upstreams == nil || *q.Upstreams == "*" {
				return apicontract.RunCounts{Queued: 1, Running: 2, Passed: 140, Failed: 9, Cancelled: 3}, nil
			}
			counts := apicontract.RunCounts{}
			for _, run := range runs {
				if !slices.Contains(strings.Split(*q.Upstreams, ","), strings.Split(run.Repo, "/")[0]) {
					continue
				}
				switch run.Status {
				case stepmodel.RunQueued:
					counts.Queued++
				case stepmodel.RunRunning:
					counts.Running++
				case stepmodel.RunPassed:
					counts.Passed++
				case stepmodel.RunFailed:
					counts.Failed++
				case stepmodel.RunCancelled:
					counts.Cancelled++
				}
			}
			return counts, nil
		}, nil
	}
}
