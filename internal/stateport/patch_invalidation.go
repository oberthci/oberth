package stateport

import "slices"

// RecordPatchInvalidation joins checkpoint facts atomically with the patch seal.
// Native progress cannot clear them, including after a restart or later empty fix.
func RecordPatchInvalidation(r *Run, paths, inFlight []string) bool {
	for _, path := range slices.Concat(paths, inFlight) {
		if !NativePlanPath(r.Admission.Plan, path) {
			return false
		}
	}
	for _, path := range paths {
		if !slices.Contains(r.Origin.PassedBeforePatch, path) {
			r.Origin.PassedBeforePatch = append(r.Origin.PassedBeforePatch, path)
		}
	}
	for _, path := range inFlight {
		if !slices.Contains(r.Origin.PrePatchInFlight, path) {
			r.Origin.PrePatchInFlight = append(r.Origin.PrePatchInFlight, path)
		}
	}
	return true
}
