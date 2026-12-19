package service_test

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
)

func TestNextAdviceRespectsActionAuthority(t *testing.T) {
	for _, scenario := range []string{"promotion policy denies agent", "scheduled rerun denies agent", "default branch push denies agent", "default hold resume denies other owner"} {
		t.Run(scenario, func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunFailed)
			nextSnapshot(&r)
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
			forbidden := "git push oberth HEAD"
			switch scenario {
			case "promotion policy denies agent":
				r.Status, r.Failure = stepmodel.RunPassed, nil
				f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
					return gitport.Ref{Name: "refs/heads/main", ObjectSHA: strings.Repeat("b", 40), CommitSHA: strings.Repeat("b", 40)}, gitport.File{Bytes: []byte("uplinks_may_promote: false\n")}, nil
				}
				forbidden = "oberth promote "
			case "scheduled rerun denies agent":
				r.Origin.Trigger, r.Origin.ScheduleEntry = model.TriggerSchedule, "nightly"
				r.Failure.Class = stepmodel.FailureInfrastructure
				forbidden = "oberth run rerun "
			case "default branch push denies agent":
				r.Ref = "refs/heads/main"
				forbidden = "git push oberth HEAD -o oberth.run=1"
			case "default hold resume denies other owner":
				r.Origin.AssistDefault, r.Origin.Actor = true, "different-owner"
			}
			f.store.native.SeedRun(r)
			var actionErr error
			switch scenario {
			case "promotion policy denies agent":
				_, actionErr = f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
			case "scheduled rerun denies agent":
				_, actionErr = f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
			case "default branch push denies agent":
				q := update()
				q.Ref = r.Ref
				_, actionErr = f.s.Decide(t.Context(), q)
			case "default hold resume denies other owner":
				call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: r.ID, Commit: strings.Repeat("c", 40)})
				_, actionErr = execute(t.Context(), call, err)
			}
			requireCode(t, actionErr, publicerr.Forbidden)
			before := f.store.Calls()
			for _, got := range readNextViews(t, f, r) {
				if !strings.HasPrefix(nextTestText(got.Next), "oberth log ") {
					t.Fatalf("next=%q; forbidden prefix=%q, action=%v", nextTestText(got.Next), forbidden, actionErr)
				}
			}
			requireAdviceReadOnly(t, f, before)
		})
	}
}

func TestNextAdviceRequiresRerunnableEvenForAdmin(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	nextSnapshot(&r)
	r.Origin.Trigger = model.TriggerPromotion
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure}
	f.store.native.SeedRun(r)
	_, actionErr := f.s.PrepareRunRerun(t.Context(), adminCaller(), apicontract.RunRerunArgs{ID: r.ID})
	if actionErr == nil {
		t.Fatal("fixture unexpectedly permits promotion rerun")
	}
	got, err := f.s.RunGet(t.Context(), admin(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("admin action refused: %v; next=%q", actionErr, nextTestText(got.Next))
	if strings.HasPrefix(nextTestText(got.Next), "oberth run rerun ") {
		t.Fatalf("next recommends a non-rerunnable run: %q", nextTestText(got.Next))
	}
}

func requireAdviceReadOnly(t *testing.T, f *fixture, before map[string]int) {
	t.Helper()
	after := f.store.Calls()
	for _, key := range []string{"Assist", "Accept", "Mutate", "Audit"} {
		if before[key] != after[key] {
			t.Fatalf("advice wrote %s", key)
		}
	}
}

func TestNextAuthorityOwnerAndAdminAcrossReads(t *testing.T) {
	for _, kind := range []string{"owner resume", "admin resume", "admin schedule", "admin promotion"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunFailed)
			nextSnapshot(&r)
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
			r.Origin.AssistDefault = true
			a := caller()
			want := "git push oberth HEAD # run_resume " + r.ID
			if kind != "owner resume" {
				a = admin()
			}
			switch kind {
			case "admin schedule":
				r.Origin.Trigger = model.TriggerSchedule
				r.Origin.ScheduleEntry = "nightly"
				r.Failure.Class = stepmodel.FailureInfrastructure
				want = "oberth run rerun " + r.ID
			case "admin promotion":
				r.Status, r.Failure, r.Origin.AssistDefault = stepmodel.RunPassed, nil, false
				f.source.File = nextPolicyFile("uplinks_may_promote: false\n")
				want = "oberth promote " + head
			}
			f.store.native.SeedRun(r)
			before := f.store.Calls()
			for i, got := range readNextViewsAs(t, f, r, a) {
				expected := want
				if i < 2 && r.Status == stepmodel.RunFailed && r.Failure.Class == stepmodel.FailureAuthor {
					expected = "oberth log " + r.ID
				}
				requireNextAdvice(t, got, expected)
			}
			requireAdviceReadOnly(t, f, before)
		})
	}
}

func nextPolicyFile(content string) func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
	return func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
		return gitport.Ref{Name: "refs/heads/main", ObjectSHA: strings.Repeat("b", 40), CommitSHA: strings.Repeat("b", 40)}, gitport.File{Bytes: []byte(content)}, nil
	}
}

func TestNextAuthorityUnknownFactsFallBackAcrossReads(t *testing.T) {
	for _, kind := range []string{"invalid promotion policy", "unavailable promotion policy", "unavailable key policy", "unavailable default", "changed default", "moved ref", "archived"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunFailed)
			nextSnapshot(&r)
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
			switch kind {
			case "invalid promotion policy":
				r.Status, r.Failure = stepmodel.RunPassed, nil
				f.source.File = nextPolicyFile("unknown: true\n")
			case "unavailable promotion policy":
				r.Status, r.Failure = stepmodel.RunPassed, nil
				f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
					return gitport.Ref{}, gitport.File{}, fixtureProblem()
				}
			case "unavailable key policy":
				f.store.PolicyError = fixtureProblem()
			case "unavailable default":
				f.source.Default = func(context.Context, string) (string, error) { return "", fixtureProblem() }
			case "changed default":
				f.source.Default = func(context.Context, string) (string, error) { return r.Ref, nil }
			case "moved ref":
				r.Failure.Class = stepmodel.FailureInfrastructure
				f.git.Resolve = func(context.Context, string, string) (gitport.Ref, error) {
					return gitport.Ref{ObjectSHA: strings.Repeat("b", 40)}, nil
				}
			case "archived":
				f.archiveRepository(t, repository)
			}
			f.store.native.SeedRun(r)
			before := f.store.Calls()
			for _, got := range readNextViews(t, f, r) {
				requireNextAdvice(t, got, "oberth log "+r.ID)
			}
			requireAdviceReadOnly(t, f, before)
		})
	}
}

func TestNextAdminResumeTracksCurrentDefault(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	nextSnapshot(&r)
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
	f.store.native.SeedRun(r)
	f.source.Default = func(context.Context, string) (string, error) { return r.Ref, nil }
	call, err := f.s.PrepareRunResume(t.Context(), adminCaller(), apicontract.RunResumeArgs{ID: r.ID, Commit: strings.Repeat("c", 40)})
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.InvalidTransition)
	for _, got := range readNextViewsAs(t, f, r, admin()) {
		if strings.Contains(nextTestText(got.Next), "run_resume") {
			t.Fatal("current default cannot resume, even for an administrator", nextTestText(got.Next))
		}
	}
}
