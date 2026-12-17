package publicerr

import (
	"reflect"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// WithNext attaches the recovery call known by the refusal's author. Its
// arguments are owned by the error; the API checks the caller's tool schema.
func (e *Error) WithNext(next *stepmodel.NextStep) *Error {
	e.next = next.Clone()
	return e
}

func (e *Error) remedyValue() any {
	if e.next == nil {
		return e.Remedy()
	}
	next := e.next.Clone()
	next.Message = e.Remedy()
	return next
}

// A combined refusal offers a call only when every selected problem agrees.
func classifiedNext(refusals []refusal, selected *Error) *stepmodel.NextStep {
	for _, entry := range refusals {
		if entry.err.Code() == selected.Code() && (!reflect.DeepEqual(entry.err.next, selected.next) || entry.err.Remedy() != selected.Remedy()) {
			return nil
		}
	}
	return selected.next.Clone()
}
