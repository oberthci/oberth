package apicontract

import "slices"

// HoldContinuation acknowledges the holds and ends delivered by a direct wait.
func (r WaitResult) HoldContinuation(previous []string) []string {
	keys := slices.Clone(previous)
	for _, h := range r.HeldNotices {
		if key := h.ContinuationKey(); !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	for _, h := range r.HoldEnds {
		if key := h.ContinuationKey(); !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}
