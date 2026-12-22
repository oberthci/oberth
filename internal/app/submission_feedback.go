package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Submitter) awaitSubmissions(ctx context.Context, initial PushResult, updates <-chan submissionOutcome) (PushResult, error) {
	wait, cancel := s.d.Deadline(ctx, 10*time.Second)
	defer cancel()
	result := cloneResult(initial)
	var failures []error
	apply := func(update submissionOutcome) {
		i := slices.IndexFunc(result.Outcomes, func(o Outcome) bool { return o.RunID == update.out.RunID })
		result.Outcomes[i] = update.out
		failures = append(failures, update.err)
	}
	for {
		select {
		case update, ok := <-updates:
			if !ok {
				return result, errors.Join(failures...)
			}
			apply(update)
		case <-wait.Done():
			// Drain completed refs. Only this goroutine owns the feedback snapshot.
			for {
				select {
				case update, ok := <-updates:
					if !ok {
						return result, errors.Join(failures...)
					}
					apply(update)
				default:
					return result, errors.Join(failures...)
				}
			}
		}
	}
}

type submissionOutcome struct {
	out Outcome
	err error
}

func (s *Submitter) startRuns(ctx context.Context, a acceptance, saved []stateport.Run, updates chan<- submissionOutcome) {
	for _, run := range a.Runs {
		if run.Prepared == nil {
			continue
		}
		id := run.Prepared.View().RunID
		out := cloneResult(a.Result).Outcomes[slices.IndexFunc(a.Result.Outcomes, func(o Outcome) bool { return o.RunID == id })]
		var failure, err error
		if run.Resume != nil {
			failure = s.dispatchResume(ctx, run.Prepared, id)
		} else {
			failure, err = s.start(ctx, saved[slices.IndexFunc(saved, func(r stateport.Run) bool { return r.ID == id })], run.Prepared)
		}
		updates <- outcomeForSubmission(out, failure, err)
	}
}

func outcomeForSubmission(out Outcome, failure, err error) submissionOutcome {
	var writeErr error
	switch {
	case err != nil:
		// A refusal is terminal only after its write committed. Keep identity
		// and the storage error even if the native refusal is also present.
		var e *Refusal
		if failure == nil && errors.As(err, &e) {
			out.Problem = e
		} else {
			out.Problem = refusal("submission", err)
		}
		if failure != nil {
			writeErr = fmt.Errorf("run %s: %w", out.RunID, err)
		}
	case failure != nil:
		var e *Refusal
		if !errors.As(failure, &e) {
			e = refusal("submission", failure)
		}
		if e.Code != "submission" {
			out.State = "failed"
		}
		out.Problem = e
	default:
		out.State = "started"
	}
	if out.Problem != nil {
		out.Problem.Ref = out.Ref
	}
	return submissionOutcome{out: out, err: writeErr}
}
