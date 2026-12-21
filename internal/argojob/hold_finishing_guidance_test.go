package argojob_test

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
)

const finishingWaitRemedy = "Use run_wait with id and until=held for a live hold; for an ended run, read run_get before resuming."

func TestFinishingResumeNamesSiblingAndWait(t *testing.T) {
	f := liveResume(t)
	sibling := nativeHeldSiblings(t, f)
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Pod == sibling.PodName {
			_, err := io.WriteString(q.Err, "incomplete helper reply\n")
			return err
		}
		return transport(ctx, q)
	}
	e := newTestExecutor(t, f.config)
	err := e.HoldResume(t.Context(), f.request)
	p := publicerr.Classify(err)
	t.Logf("resume refusal: %v", err)
	if err == nil || p.Reason() != "run is still finishing" || !strings.Contains(p.Detail, sibling.Step) || !strings.Contains(p.Remedy(), "run_wait") || !strings.Contains(p.Remedy(), "until=held") {
		t.Fatal("finishing refusal omitted the sibling or readiness wait", p)
	}
	if f.writes != 0 || f.dispatches != 0 {
		t.Fatal("refusal dispatched work", f.writes, f.dispatches)
	}
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	listed := checkListedHold(t, rows, p.Reason())
	if listed.Detail != p.Detail || listed.Remedy != p.Remedy() {
		t.Fatal("hold list disagrees with refusal", listed, p)
	}
	f.pods.ExecFunc = transport
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	if f.dispatches != 1 {
		t.Fatal("settled sibling still blocked explicit resume", f.dispatches)
	}
}
