package publicerr

// Owner identifies who can resolve a failure; it is not a run status.
type Owner string

const (
	OwnerAuthor         Owner = "author"
	OwnerOperator       Owner = "operator"
	OwnerInfrastructure Owner = "infrastructure"
	OwnerInvariant      Owner = "invariant"
)

func (o Owner) Valid() bool {
	switch o {
	case OwnerAuthor, OwnerOperator, OwnerInfrastructure, OwnerInvariant:
		return true
	}
	return false
}

// WithOwner records the producing boundary's diagnosis without changing its code.
func (e *Error) WithOwner(owner Owner) *Error {
	if !owner.Valid() {
		panic("publicerr.WithOwner requires a valid owner")
	}
	e.owner = owner
	return e
}

// Owner defaults to the code's resolution class; an invariant always needs a bug fix.
func (e *Error) Owner() Owner {
	if e.Code() == Invariant {
		return OwnerInvariant
	}
	if e != nil && e.owner.Valid() {
		return e.owner
	}
	switch e.Code() {
	case Unavailable:
		return OwnerInfrastructure
	case Forbidden, SchemaRefused, DatabaseTooLarge:
		return OwnerOperator
	default:
		return OwnerAuthor
	}
}

// Retryable permits retry advice only for a diagnosed temporary dependency failure.
func (e *Error) Retryable() bool {
	return e != nil && e.Code() == Unavailable && e.Owner() == OwnerInfrastructure
}

func mergedOwner(current, next Owner) Owner {
	if next == OwnerInvariant || current == OwnerInvariant {
		return OwnerInvariant
	}
	if next == OwnerOperator || current == OwnerOperator {
		return OwnerOperator
	}
	if next == OwnerAuthor || current == OwnerAuthor {
		return OwnerAuthor
	}
	return OwnerInfrastructure
}

// OwnerRemedy explains the repair for a classified server-side delivery failure.
func OwnerRemedy(owner Owner) string {
	switch owner {
	case OwnerAuthor:
		return "Correct the workflow input or policy before starting a new run."
	case OwnerOperator:
		return "Ask the operator to repair the service, configuration or access before starting a new run."
	case OwnerInfrastructure:
		return "Read the run's state; a new run may succeed after the temporary service failure recovers."
	case OwnerInvariant:
		return "Report the run and server diagnostics as an Oberth bug before starting a new run."
	}
	return ""
}
