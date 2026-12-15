package apicontract_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldContinuationRetiresEndedKeys(t *testing.T) {
	previous := make([]string, 256)
	for i := range previous {
		previous[i] = fmt.Sprintf("node:pod:%d", i+1)
	}
	original := slices.Clone(previous)
	result := apicontract.WaitResult{HeldNotices: []model.HeldNotice{{NodeID: "node", PodUID: "pod", Generation: 257}}, HoldEnds: []model.HoldEnd{{HeldNotice: model.HeldNotice{NodeID: "node", PodUID: "pod", Generation: 1}}}}
	got := result.HoldContinuation(previous)
	if len(got) != 256 || slices.Contains(got, previous[0]) || !slices.Contains(got, "node:pod:257") || !slices.Equal(previous, original) {
		t.Fatal(got, previous)
	}
}
