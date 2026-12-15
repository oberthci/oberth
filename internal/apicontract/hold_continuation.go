package apicontract

import (
	"github.com/oberthci/oberth/internal/model"
	"slices"
)

// HoldContinuation retains live-hold keys; delivered ends retire their keys.
func (r WaitResult) HoldContinuation(previous []string) []string {
	keys := slices.DeleteFunc(append([]string{}, previous...), func(key string) bool {
		return slices.ContainsFunc(r.HoldEnds, func(end model.HoldEnd) bool { return end.ContinuationKey() == key })
	})
	for _, h := range r.HeldNotices {
		if key := h.ContinuationKey(); !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}
