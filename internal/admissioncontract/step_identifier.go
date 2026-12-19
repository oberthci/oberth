package admissioncontract

import "github.com/oberthci/oberth/internal/model"

// StepIdentifier keeps static plan selectors whole within the admitted plan's
// byte bound. Looped invocations are not eligible for holds. This display check
// grants no hold authority and does not apply the native node identifier limit.
func StepIdentifier(step string) string {
	return model.CIFactIdentifier(step, MaxPlanBytes)
}
