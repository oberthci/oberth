package main

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
)

type continuationNativeProbe struct {
	*holdNativeProbe
	continued argojob.HoldResumeRequest
}

func (p *continuationNativeProbe) ContinueHoldResume(_ context.Context, q argojob.HoldResumeRequest) (int64, bool, error) {
	p.continued = q
	return 9, true, p.nativeErr
}

func TestUpstreamContinuationPreservesPatchRefusalInput(t *testing.T) {
	for _, patch := range []string{"", "changed revision"} {
		p := &continuationNativeProbe{holdNativeProbe: newHoldProbe(t)}
		p.nativeErr = errors.New("native continuation refusal")
		q := apicontract.RunResumeArgs{ID: p.run.ID, Step: "build", FromStep: "gen", PodUID: "held-pod", HoldGeneration: 3, Patch: patch}
		result, found, err := (heldRuns{p}).ContinueResume(t.Context(), p.run, q)
		if !found || !errors.Is(err, p.nativeErr) || result.Cycle != 9 || result.Run != p.run.ID || result.Mode != "held" {
			t.Fatal("continuation result changed", result, found, err)
		}
		got := p.continued
		want := argojob.HoldResumeRequest{Binding: p.binding, FromStep: q.FromStep, Patch: patch, Hold: model.LiveHold{HeldNotice: model.HeldNotice{Step: q.Step, PodUID: q.PodUID, Generation: q.HoldGeneration}}}
		if !reflect.DeepEqual(got, want) {
			t.Fatal("continuation dropped selection or submitted patch")
		}
	}
}
