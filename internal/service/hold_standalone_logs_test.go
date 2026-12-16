package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestStandaloneLogLabelsKeepFirstInspection(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(map[bool]string{false: "fake", true: "store"}[real], func(t *testing.T) { checkStandaloneLogLabels(t, real) })
	}
}

func checkStandaloneLogLabels(t *testing.T, real bool) {
	t.Helper()
	var f *fixture
	if real {
		f, _, _ = observationHoldFixture(t)
	} else {
		f = heldFixture(t)
	}
	f.logs.ReadFunc = func(context.Context, stateport.Run, apicontract.RunLogsArgs) (apicontract.LogResult, error) {
		return apicontract.LogResult{Content: "failure", Selection: logcontract.Selector{Step: "build", StepSet: true}}, nil
	}
	c := holdWorker()
	c.LeaseSession = ""
	readers := []struct{ label, host string }{{"reader-one", "box"}, {"reader-two", "box"}, {"reader-one", "other-box"}, {"reader-one", "box"}}
	for i, reader := range readers {
		c.Agent, c.Host = reader.label, reader.host
		f.offset.Store(int64(time.Duration(i) * time.Minute))
		call, err := f.s.PrepareRunLogs(t.Context(), c, apicontract.RunLogsArgs{ID: runID, Step: "build"})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
	}
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	got, err := execute(t.Context(), call, err)
	if err != nil || len(got.Holds) != 1 {
		t.Fatal(got, err)
	}
	people := got.Holds[0].Participants
	if len(people) != 3 {
		t.Fatal("standalone inspection lost a label", people)
	}
	for i, p := range people {
		if p.Label != readers[i].label || p.Host != readers[i].host || !p.Actions["looked"].Equal(at().Add(time.Duration(i)*time.Minute)) {
			t.Fatal("first inspection changed", p)
		}
	}
}
