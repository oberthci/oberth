package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type pushResumeNative struct {
	resumeNativeStub
	plans, applies    int
	planErr, applyErr error
}

func (n *pushResumeNative) PrepareResume(ctx context.Context, old stateport.Run, id, commit string) (nativebinding.ResumePlan, error) {
	n.plans++
	plan, err := n.resumeNativeStub.PrepareResume(ctx, old, id, commit)
	if n.planErr != nil {
		err = n.planErr
	}
	return plan, err
}
func (n *pushResumeNative) ApplyResume(ctx context.Context, id string) error {
	n.applies++
	if err := n.resumeNativeStub.ApplyResume(ctx, id); err != nil {
		return err
	}
	return n.applyErr
}
func pushResumeFixture(t *testing.T) (*fixture, *app.Submitter, *pushResumeNative, stateport.Run, app.Receive) {
	t.Helper()
	f, _, _, old := appResumeFixture(t)
	n := &pushResumeNative{resumeNativeStub: resumeNativeStub{Native: f.native, runs: f.runs}}
	f.d.Native = n
	f.runs.DecideFunc = func(_ context.Context, u service.RefUpdate) (service.Decision, error) {
		d := decision(u, "")
		if u.Resume {
			d.Resume = &old
		}
		return d, nil
	}
	s, err := app.New(f.d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	r := receive()
	r.ID, r.Source = "fix-push", f.source
	r.Updates[0].Request.RunID = "r2"
	r.Updates[0].Request.Ref.ObjectSHA = strings.Repeat("f", 40)
	r.Updates[0].Request.Ref.CommitSHA = strings.Repeat("f", 40)
	r.Updates[0].PreviousSHA = old.ObjectSHA
	r.Updates[0].Resume = true
	return f, s, n, old, r
}
func TestPushResumeUsesTerminalPathAfterDelivery(t *testing.T) {
	t.Parallel()
	f, s, n, old, r := pushResumeFixture(t)
	before, _ := json.Marshal(old)
	if _, err := s.Gate(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if n.plans != 0 || n.applies != 0 || saved(f, r.ID) {
		t.Fatal("gate planned or dispatched resume")
	}
	out, err := s.Deliver(t.Context(), r)
	if err != nil || n.plans != 1 || n.applies != 1 || f.creates.Load() != 1 {
		t.Fatal(out, err, n.plans, n.applies, f.creates.Load())
	}
	next := checkPushResumeSuccessor(t, f, old)
	if !strings.Contains(strings.Join(out.Lines(), "\n"), "resumed; not evidence") {
		t.Fatal(out.Lines())
	}
	after, _ := f.runs.Run(t.Context(), old.ID)
	body, _ := json.Marshal(after)
	if string(before) != string(body) {
		t.Fatal("predecessor changed")
	}
	checkPushResumeReplay(t, s, r, n)
	checkResumedFullRerun(t, f, s, next)
}
func checkPushResumeSuccessor(t *testing.T, f *fixture, old stateport.Run) stateport.Run {
	t.Helper()
	next, err := f.runs.Run(t.Context(), "r2")
	if err != nil || !next.Origin.Assisted || next.Origin.ResumedFrom != old.ID || next.Origin.NativeUID() != old.Origin.NativeUID() || next.Admission.CommitSHA != strings.Repeat("f", 40) {
		t.Fatal(next, err)
	}
	return next
}

func checkPushResumeReplay(t *testing.T, s *app.Submitter, r app.Receive, n *pushResumeNative) {
	t.Helper()
	replay, err := s.Deliver(t.Context(), r)
	if err != nil || n.applies != 1 || n.plans != 1 || len(replay.Outcomes) != 1 || replay.Outcomes[0].RunID != "r2" || !strings.Contains(strings.Join(replay.Lines(), "\n"), "resumed; not evidence") {
		t.Fatal("receive replay retried", replay, err)
	}
}

func TestPushResumeFallsBackBeforeAcceptance(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, reason, want string }{
		{"pipeline", "", "pipeline changed; full run"},
		{"window", "resume window ended; push for a full run", "resume window ended; full run"},
		{"unsafe", "step cannot resume; push for a full run", "step cannot resume; full run"},
		{"finishing", "run is still finishing", "run is still finishing; full run"},
		{"native unavailable", "native unavailable", "resume unavailable; full run"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkPushResumeFallback(t, tc.name, tc.reason, tc.want)
		})
	}
}
func checkPushResumeFallback(t *testing.T, name, reason, want string) {
	t.Helper()
	f, s, n, _, r := pushResumeFixture(t)
	if name == "pipeline" {
		w := workflow()
		w.Spec.Templates[0].Container.Command = []string{"false"}
		f.setDocument(w)
		r.Source = f.source
		f.d.Source = f.source
		var err error
		s, err = app.New(f.d)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close(context.Background()) }()
	} else {
		n.planErr = publicerr.New(publicerr.InvalidTransition, reason, "Push a full run.", nil)
	}
	if _, err := s.Gate(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	out, err := s.Deliver(t.Context(), r)
	if err != nil || n.applies != 0 || f.creates.Load() != 2 || len(out.Outcomes) != 1 || out.Outcomes[0].Reason != want || len(want) > 40 {
		t.Fatal(out, err, n.applies, f.creates.Load())
	}
	f.checkPushFallbackReceipt(t, s, r, want)
}

func (f *fixture) checkPushFallbackReceipt(t *testing.T, s *app.Submitter, r app.Receive, want string) {
	t.Helper()
	run, err := f.runs.Run(t.Context(), "r2")
	replay, replayErr := s.Deliver(t.Context(), r)
	if replayErr != nil || replay.Outcomes[0].Reason != want {
		t.Fatal("fallback replay lost reason", replay, replayErr)
	}
	if err != nil || run.Origin.Resumed() || run.Origin.Assisted {
		t.Fatal("fallback is not a full ordinary run", run, err)
	}
}

func TestPushResumeDispatchFailureNeverStartsFullRun(t *testing.T) {
	t.Parallel()
	f, s, n, _, r := pushResumeFixture(t)
	n.applyErr = errors.New("write reply lost")
	out, err := s.Deliver(t.Context(), r)
	if err != nil || n.applies != 1 || f.creates.Load() != 1 || len(out.Outcomes) != 1 || out.Outcomes[0].Problem == nil {
		t.Fatal(out, err, n.applies, f.creates.Load())
	}
	if _, err = s.Deliver(t.Context(), r); err != nil || n.applies != 1 || f.creates.Load() != 1 {
		t.Fatal("replay started work", err)
	}
}
func TestPushWithoutResumeKeepsFullRun(t *testing.T) {
	t.Parallel()
	f, s, n, _, r := pushResumeFixture(t)
	r.Updates[0].Resume = false
	r.Updates[0].Run = true
	if _, err := s.Gate(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	out, err := s.Deliver(t.Context(), r)
	if err != nil || n.plans != 0 || n.applies != 0 || f.creates.Load() != 2 || out.Outcomes[0].Reason != "" {
		t.Fatal(out, err)
	}
}
func TestPushResumeMultiRefAcceptsTogether(t *testing.T) {
	t.Parallel()
	f, s, n, _, r := pushResumeFixture(t)
	decide := f.runs.DecideFunc
	f.runs.DecideFunc = func(ctx context.Context, u service.RefUpdate) (service.Decision, error) {
		if u.Ref == "refs/heads/second" {
			d := decision(u, "")
			if u.Resume {
				d.ResumeReason = "latest run still running; full run"
			}
			return d, nil
		}
		return decide(ctx, u)
	}
	second := r.Updates[0]
	second.Request.RunID, second.Request.Ref.Name = "r3", "refs/heads/second"
	second.PreviousSHA = ""
	r.Updates = append(r.Updates, second)
	f.runs.BeforeAccept = func(ctx context.Context, b stateport.BatchAcceptance) error {
		if b.ReceiveID == r.ID && (len(b.Runs) != 2 || len(b.Received) != 2) {
			t.Error("split batch", b)
		}
		return nil
	}
	if _, err := s.Gate(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	out, err := s.Deliver(t.Context(), r)
	if err != nil || len(out.Outcomes) != 2 || n.applies != 1 || f.creates.Load() != 2 || out.Outcomes[1].Reason != "latest run still running; full run" {
		t.Fatal(out, err, n.applies, f.creates.Load())
	}
	requirePushFallbackLine(t, out.Lines()[1], "  latest run still running; full run")
}

func requirePushFallbackLine(t *testing.T, receipt, want string) {
	t.Helper()
	if !slices.Contains(strings.Split(receipt, "\n"), want) {
		t.Fatal(receipt)
	}
}

func TestPushResumeStoreRefusalFallsBackWithoutNativeEffect(t *testing.T) {
	t.Parallel()
	for _, code := range []publicerr.Code{publicerr.InvalidTransition, publicerr.Conflict} {
		f, s, n, _, r := pushResumeFixture(t)
		attempts := 0
		f.runs.BeforeAccept = func(_ context.Context, b stateport.BatchAcceptance) error {
			attempts++
			if b.Runs[0].Resume != nil {
				return publicerr.New(code, "workspace state; push for a full run", "Push a full run.", nil)
			}
			return nil
		}
		out, err := s.Deliver(t.Context(), r)
		if err != nil || attempts != 2 || n.applies != 0 || f.creates.Load() != 2 || out.Outcomes[0].Reason != "workspace state; full run" {
			t.Fatal(out, err, attempts, n.applies, f.creates.Load())
		}
		next, err := f.runs.Run(t.Context(), "r2")
		if err != nil || next.Origin.Resumed() || next.Origin.Assisted {
			t.Fatal("store refusal inserted resume", next, err)
		}
	}
}

func TestPushResumeRetainsPriorAssistMode(t *testing.T) {
	t.Parallel()
	for _, explicit := range []bool{false, true} {
		f, old := rerunAssistFixture(t, explicit)
		f.d.AssistDefault = false
		read := f.source.Read
		f.source.Read = func(ctx context.Context, revision gitport.Revision, path string) (gitport.File, error) {
			revision.Commit = *old.CommitSHA
			return read(ctx, revision, path)
		}
		f.d.Source = f.source
		n := &rerunResumeNative{resumeNativeStub{Native: f.native, runs: f.runs}}
		f.d.Native = n
		f.runs.DecideFunc = func(_ context.Context, u service.RefUpdate) (service.Decision, error) {
			d := decision(u, "")
			if u.Resume {
				d.Resume = &old
			}
			return d, nil
		}
		s, err := app.New(f.d)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close(context.Background()) })
		r := receive()
		r.ID = "inherit"
		r.Source = f.source
		r.Updates[0].Resume = true
		r.Updates[0].Request.RunID = "inherited"
		r.Updates[0].Request.Ref.Name = old.Ref
		r.Updates[0].Request.Ref.ObjectSHA = strings.Repeat("f", 40)
		r.Updates[0].Request.Ref.CommitSHA = strings.Repeat("f", 40)
		out, err := s.Deliver(t.Context(), r)
		if err != nil || !n.applied || out.Outcomes[0].Reason != "resumed; not evidence" {
			t.Fatal("one option lost prior assistance", out, err)
		}
		next, err := f.runs.Run(t.Context(), "inherited")
		if err != nil || next.Origin.AssistDefault != old.Origin.AssistDefault || next.Origin.AssistRequested != old.Origin.AssistRequested {
			t.Fatal(next.Origin, err)
		}
	}
}

func TestPushResumeReportsPendingCollection(t *testing.T) {
	f, s, native, _, r := pushResumeFixture(t)
	const want = "run is still finishing; this push runs in full (a resume is possible in about 57 s)"
	f.runs.DecideFunc = func(_ context.Context, u service.RefUpdate) (service.Decision, error) {
		d := decision(u, "")
		if u.Resume {
			d.ResumeReason = want
		}
		return d, nil
	}
	if _, err := s.Gate(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	out, err := s.Deliver(t.Context(), r)
	if err != nil || len(out.Outcomes) != 1 || out.Outcomes[0].Reason != want || native.plans != 0 || native.applies != 0 {
		t.Fatal(out, err)
	}
	requirePushFallbackLine(t, out.Lines()[0], "  "+want)
	f.checkPushFallbackReceipt(t, s, r, want)
}
