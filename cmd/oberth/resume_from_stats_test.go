package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/service"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestResumeFromStepStatsRendering(t *testing.T) {
	stats := model.AssistStats{Totals: model.AssistStatsCounts{Resumes: 3, ResumesByFromStep: map[string]int{"gen": 2, "build": 1}}}
	raw, err := json.Marshal(stats)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err = json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = renderHoldStats(&out, value, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Resume from build: 1\nResume from gen: 2\n") {
		t.Fatal(out.String())
	}
}

func TestResumeFromStepNativeAdapter(t *testing.T) {
	p := newHoldProbe(t)
	before := func(context.Context) (string, error) { return "cycle-1", nil }
	if err := (heldRuns{p}).Resume(t.Context(), p.run, p.hold, service.HoldResumption{FromStep: "gen", BeforeResume: before, BeforeDispatch: func(context.Context) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	if p.resumeRequest.FromStep != "gen" || p.resumeRequest.BeforeResume == nil || p.resumeRequest.BeforeDispatch == nil {
		t.Fatal("native adapter lost upstream request", p.resumeRequest)
	}
}

type upstreamContinueProbe struct {
	*holdNativeProbe
	q argojob.HoldResumeRequest
}

func (p *upstreamContinueProbe) ContinueHoldResume(_ context.Context, q argojob.HoldResumeRequest) (int64, bool, error) {
	p.q = q
	return 3, true, nil
}
func TestResumeFromStepContinuationAdapter(t *testing.T) {
	p := &upstreamContinueProbe{holdNativeProbe: newHoldProbe(t)}
	out, found, err := (heldRuns{p}).ContinueResume(t.Context(), p.run, apicontract.RunResumeArgs{FromStep: "gen", PodUID: "old-pod", HoldGeneration: 2})
	if err != nil || !found || out.Cycle != 3 {
		t.Fatal(out, found, err)
	}
	if p.q.Binding != p.binding || p.q.FromStep != "gen" || p.q.Hold.PodUID != "old-pod" || p.q.Hold.Generation != 2 {
		t.Fatal(p.q)
	}
}
