package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReviewClaimReminderKeepsRunAction(t *testing.T) {
	for _, mode := range []string{"author-failure", "resumed-pass", "assisted-pass", "ordinary-pass"} {
		t.Run(mode, func(t *testing.T) {
			checkReviewClaimRunAction(t, mode)
		})
	}
}

func checkReviewClaimRunAction(t *testing.T, mode string) {
	t.Helper()
	p, r := reviewClaimRunFixture(t, mode)
	read := func() string {
		call, err := p.f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
		v, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		return nextTestText(v.Next)
	}
	original := read()
	originalViews := readNextViews(t, p.f, r)
	if original == "" {
		t.Fatal("fixture has no run action")
	}
	for _, elapsed := range []time.Duration{45 * time.Minute, time.Hour} {
		p.f.offset.Store(int64(elapsed))
		got := read()
		for i, view := range readNextViews(t, p.f, r) {
			want := nextTestText(originalViews[i].Next)
			if nextTestText(view.Next) != want {
				t.Errorf("%s: reader action %q replaced by %q", elapsed, want, nextTestText(view.Next))
			}
		}
		if !strings.Contains(got, original) {
			t.Errorf("%s: run action %q replaced by %q", elapsed, original, got)
		}
	}
}

func reviewClaimRunFixture(t *testing.T, mode string) (*peopleFixture, stateport.Run) {
	t.Helper()
	p := people(t)
	status := stepmodel.RunPassed
	if mode == "author-failure" {
		status = stepmodel.RunFailed
	}
	r := p.f.seed(status)
	nextSnapshot(&r)
	switch mode {
	case "author-failure":
		r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
	case "resumed-pass":
		r.Origin.ResumedFrom = resumedID
	case "assisted-pass":
		r.Origin.Assisted = true
	}
	p.f.store.native.SeedRun(r)
	issue := seedRunIssue(t, p, repository, "topic")
	call, err := p.f.s.PrepareIssueLock(t.Context(), workerCaller(), apicontract.IssueLockArgs{ID: issue.ID, Agent: "lane"})
	_, err = execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}

	return p, r
}
