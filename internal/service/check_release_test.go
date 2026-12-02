package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/service"
)

func TestProposedReleaseTagReachesTheReadOnlyCheckPort(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"v1.2.3", "v6.12.111-r4", "v5.15.221-r2", "v2.0.0-rc.2"} {
		f := setup(t)
		called := false
		f.exec.InspectFunc = func(_ context.Context, q service.CheckRequest) (apicontract.RunCheckResult, error) {
			called = true
			if q.ReleaseTag != version || q.Request.Ref != strings.Repeat("a", 40) || q.Request.Repo != repository {
				t.Fatal("proposed release identity was lost", q)
			}
			return apicontract.RunCheckResult{OK: true, ReleaseTag: q.ReleaseTag}, nil
		}
		call, err := f.s.PrepareRunCheck(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunCheckArgs{Repo: repository, Ref: strings.Repeat("a", 40), ReleaseTag: version})
		if err != nil {
			t.Fatal(err)
		}
		result, err := call(t.Context())
		if err != nil || !called || result.ReleaseTag != version {
			t.Fatal("release check did not reach wiring", result, err)
		}
	}
	f := setup(t)
	if _, err := f.s.PrepareRunCheck(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunCheckArgs{Repo: repository, ReleaseTag: "ordinary-tag"}); err == nil {
		t.Fatal("non-release tag passed release preflight")
	}
}
