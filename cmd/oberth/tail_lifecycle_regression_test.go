package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func TestTailHandoffContinuesRetainedFragment(t *testing.T) {
	f := newRunningTailFixture(t)
	f.pods.text = "retained-part"
	f.captureCheckpoint(t.Context(), t, 1)
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		switch waits {
		case 1:
			f.pods.text += " completion\n"
		case 2:
			f.finish(ctx, t)
		default:
			return context.DeadlineExceeded
		}
		return nil
	}
	code := f.app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail", "--follow"})
	if code != 0 || strings.Count(f.out.String(), " completion\n") != 1 {
		t.Fatalf("handoff lost split line: code=%d waits=%d out=%q diagnostic=%q", code, waits, f.out.String(), f.diagnostic.String())
	}
}

func TestTailFollowsSourceRotation(t *testing.T) {
	for _, captured := range []bool{false, true} {
		t.Run(map[bool]string{false: "before capture", true: "recorded rotation"}[captured], func(t *testing.T) {
			f := newRunningTailFixture(t)
			if captured {
				f.captureCheckpoint(t.Context(), t, 1)
			}
			waits := 0
			f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
				waits++
				switch waits {
				case 1:
					f.pods.text = "new\n"
					if captured {
						f.captureCheckpoint(ctx, t, 2)
					}
				case 2:
					f.pods.text += "next\n"
				case 3:
					f.finish(ctx, t)
				default:
					return context.DeadlineExceeded
				}
				return nil
			}
			code := f.app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail", "--follow"})
			if code != 0 || strings.Count(f.out.String(), "new\n") != 1 || strings.Count(f.out.String(), "next\n") != 1 {
				t.Fatalf("rotation lost output: code=%d waits=%d out=%q diagnostic=%q", code, waits, f.out.String(), f.diagnostic.String())
			}
		})
	}
}

func TestTailNativeCallsPerPoll(t *testing.T) {
	f := newRunningTailFixture(t)
	gets := 0
	f.pods.GetFunc = func() (*core.Pod, error) { gets++; return f.pods.Object.DeepCopy(), nil }
	waits, previousGets, previousOpens := 0, 0, 0
	f.app.config.Wait = func(context.Context, time.Duration) error {
		waits++
		t.Logf("poll=%d pod_gets=%d pod_logs=%d", waits, gets-previousGets, f.pods.Opens-previousOpens)
		if waits == 2 && (gets-previousGets != 0 || f.pods.Opens-previousOpens != 0) {
			t.Errorf("steady poll reopened native source: gets=%d logs=%d", gets-previousGets, f.pods.Opens-previousOpens)
		}
		previousGets, previousOpens = gets, f.pods.Opens
		if waits == 2 {
			return context.Canceled
		}
		return nil
	}
	f.app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail", "--follow", "--detail"})
	if waits != 2 {
		t.Fatal("did not observe two polls", waits, f.diagnostic.String())
	}
}

func TestTailEndsWhenStepFinishesBeforeRun(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPassed, stepmodel.StepFailed} {
		t.Run(string(status), func(t *testing.T) {
			f := newRunningTailFixture(t)
			waits := 0
			f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
				waits++
				if waits > 2 {
					return context.DeadlineExceeded
				}
				if waits == 1 {
					f.pods.text += "final fragment"
					f.setStatus(ctx, t, status)
				}
				return nil
			}
			code := f.app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail", "--follow"})
			if code != 0 || waits != 1 || strings.Count(f.out.String(), "final fragment\n") != 1 {
				t.Fatalf("finished step waited for whole run/archive: code=%d waits=%d out=%q diagnostic=%q", code, waits, f.out.String(), f.diagnostic.String())
			}
		})
	}
}

func TestStoppedStepSourcePage(t *testing.T) {
	f, pods, caller := heldLogReader(t)
	pods.Object.Status.ContainerStatuses[0].Ready = false
	pods.text = "final fragment"
	path := f.run.Admission.Plan.Entries[0].Path
	if err := f.owner.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: path, Name: "build", Status: stepmodel.StepPassed, AttemptCount: 1, Attempts: []stepmodel.StepAttempt{{NodeID: "node", PodName: pods.Object.Name, Status: stepmodel.StepPassed}}}}}); err != nil {
		t.Fatal(err)
	}
	call, err := f.svc.PrepareRunLogs(liveLogContext(t), caller, apicontract.RunLogsArgs{ID: f.run.ID, Step: path, NodeID: "node", Container: "main", SourceOffset: new(int64(0))})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(liveLogContext(t))
	if err != nil || page.Meta.Follow || page.Content != pods.text {
		t.Fatalf("finished step not flushed: follow=%v body=%q err=%v", page.Meta.Follow, page.Content, err)
	}
}

func TestTailHandoffFinishesBeforeNextNativePoll(t *testing.T) {
	f := newRunningTailFixture(t)
	f.pods.text = "retained-part"
	f.captureCheckpoint(t.Context(), t, 1)
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if waits > 1 {
			return context.DeadlineExceeded
		}
		f.pods.text += " completion\n"
		f.finish(ctx, t)
		return nil
	}
	f.follow(t, &waits, 1)
	if strings.Count(f.out.String(), " completion\n") != 1 {
		t.Fatal("archive handoff lost continuation", f.out.String())
	}
}

func TestTailDoesNotEmitOmittedLongRecordSuffix(t *testing.T) {
	f := newRunningTailFixture(t)
	f.pods.text = strings.Repeat("x", 70000)
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		switch waits {
		case 1:
			f.pods.text += "suffix\nnext\n"
		case 2:
			f.finish(ctx, t)
		default:
			return context.DeadlineExceeded
		}
		return nil
	}
	f.follow(t, &waits, 2)
	if strings.Contains(f.out.String(), "suffix\n") || strings.Count(f.out.String(), "next\n") != 1 {
		t.Fatal("unknown partial record escaped", len(f.out.String()))
	}
}

func TestTailDoesNotEmitOmittedLongRecordSuffixAfterRestart(t *testing.T) {
	f := newRunningTailFixture(t)
	largerRetainedSourceStore(t, f.reader, f.run.ID)
	f.pods.text = strings.Repeat("x", 70000)
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		switch waits {
		case 1:
			f.reader.owner.sources.closeRun(f.run.ID)
			f.pods.text += "suffix\nnext\n"
		case 2:
			f.finish(ctx, t)
		default:
			return context.DeadlineExceeded
		}
		return nil
	}
	f.follow(t, &waits, 2)
	if strings.Contains(f.out.String(), "suffix\n") || strings.Count(f.out.String(), "next\n") != 1 {
		t.Fatalf("omitted record changed across restart: %q", f.out.String())
	}
}
