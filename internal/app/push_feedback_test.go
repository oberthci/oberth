package app_test

import (
	"context"
	"fmt"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/app"
)

func TestPushSubmissionProblemStillNamesEveryCreatedRun(t *testing.T) {
	for _, state := range []string{"accepted", "failed"} {
		t.Run(state, func(t *testing.T) {
			result := app.PushResult{Outcomes: []app.Outcome{{Ref: "refs/heads/topic", RunID: "r1", State: state, Problem: &app.Refusal{Code: "submission", Ref: "refs/heads/topic"}}}}
			if !strings.Contains(strings.Join(result.Lines(), "\n"), "refs/heads/topic r1:") {
				t.Fatal(result.Lines())
			}
		})
	}
}

func TestSlowMultiRefCreationNamesEveryRunAtFeedbackDeadline(t *testing.T) {
	f := newFixture(t)
	clock := newDeadlineClock()
	f.d.Deadline = clock.deadline
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f.native.CreateFunc = func(ctx context.Context, p *admissioncontract.PreparedAdmission) (nativebinding.RunBinding, error) {
		f.creates.Add(1)
		if p.View().RunID == "r1" {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nativebinding.RunBinding{}, ctx.Err()
			}
		}
		return binding(p.View()), ctx.Err()
	}
	s := f.new(t)
	t.Cleanup(unblock)
	r := receive()
	r.Source = f.source
	second := r.Updates[0]
	second.Request.RunID, second.Request.Ref.Name = "r2", "refs/heads/second"
	r.Updates = append(r.Updates, second)
	if _, err := s.Gate(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	<-clock.calls
	done := make(chan app.PushResult, 1)
	go func() {
		result, err := s.Deliver(t.Context(), r)
		if err != nil {
			t.Error(err)
		}
		done <- result
	}()
	wait := feedbackDeadline(clock)
	<-entered
	beforeDeadline(t, clock, wait, 10*time.Second)
	result := <-done
	lines := strings.Join(result.Lines(), "\n")
	for i, ref := range []string{"refs/heads/topic", "refs/heads/second"} {
		if !strings.Contains(lines, fmt.Sprintf("%s r%d: run accepted.", ref, i+1)) || !strings.Contains(lines, publicerr.RunListCommand("origin/team/widget", ref)) {
			t.Fatal("feedback deadline lost a created run or its exact lookup command", lines)
		}
	}
	unblock()
	closeSubmitter(t, s)
	if f.creates.Load() != 2 {
		t.Fatal("feedback deadline cancelled creation", f.creates.Load())
	}
}
