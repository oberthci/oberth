package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type failingObservationRead struct {
	service.RunStore
	cause   error
	arrived chan struct{}
	release chan struct{}
}

func (r failingObservationRead) Run(context.Context, string) (stateport.Run, error) {
	r.arrived <- struct{}{}
	<-r.release
	problem := publicerr.New(publicerr.Unavailable, "Run state could not be read.", "Read the run again.", r.cause)
	return stateport.Run{}, fmt.Errorf("dependency read: %w", problem)
}

func TestRV1ObservationFailureRetainsPrivateCause(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	v := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID})
	cause := errors.New("private observation dependency detail")
	logged := make(chan error, 8)
	f.c.OnError = func(err error) { logged <- err }
	failure := failingObservationRead{db, cause, make(chan struct{}, 8), make(chan struct{})}
	f.c.Runs = failure
	f.restart(t)
	type outcome struct {
		task apicontract.Task
		err  error
	}
	results := make(chan outcome, 8)
	for range 8 {
		go func() {
			task, err := f.s.ReadTask(t.Context(), workerCaller(), v.TaskID, false)
			results <- outcome{task, err}
		}()
	}
	for range 8 {
		<-failure.arrived
	}
	close(failure.release)
	var frozen json.RawMessage
	for range 8 {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		got := result.task
		data, _ := json.Marshal(got)
		if got.Status != "failed" || strings.Contains(string(data), cause.Error()) || !strings.Contains(string(got.Error), v.TaskID) {
			t.Fatal("failure lost its safe correlated receipt", string(data))
		}
		if frozen != nil && !bytes.Equal(frozen, got.Error) {
			t.Fatal("concurrent readers changed the frozen failure")
		}
		frozen = got.Error
	}
	checkObservationDiagnostic(t, logged, cause, v.TaskID)
	checkFrozenObservationFailure(t, f, db, apicontract.Task{TaskID: v.TaskID, Error: frozen})
	if len(logged) != 0 {
		t.Fatal("polling logged the terminal cause again")
	}
}

func checkObservationDiagnostic(t *testing.T, logged chan error, cause error, id string) {
	t.Helper()
	if len(logged) != 1 {
		t.Fatal("terminal failure must record one private cause", len(logged))
	}
	if err := <-logged; !errors.Is(err, cause) || !strings.Contains(err.Error(), id) || !strings.Contains(err.Error(), cause.Error()) {
		t.Fatal("diagnostic lost the original cause or Task correlation", err)
	}
}

func checkFrozenObservationFailure(t *testing.T, f *fixture, db service.RunStore, frozen apicontract.Task) {
	t.Helper()
	f.c.Runs = db
	f.restart(t)
	for range 3 {
		if got := readObservation(t, f, frozen.TaskID); got.Status != "failed" || !bytes.Equal(got.Error, frozen.Error) {
			t.Fatal("restart or polling rewrote the terminal failure", got)
		}
	}
}
