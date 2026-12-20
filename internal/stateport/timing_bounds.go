package stateport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// BoundNativeTiming keeps whole first/latest evidence. Any discarded middle
// history becomes explicitly incomplete, never a joined continuous interval.
func BoundNativeTiming(t stepmodel.NativeTiming, key string) stepmodel.NativeTiming {
	t = t.Clone()
	t.Attempts, t.Omitted.Attempts = retainEnds(t.Attempts, 4, t.Omitted.Attempts)
	t.Causes, t.Omitted.Causes = retainEnds(t.Causes, 8, t.Omitted.Causes)
	if len(t.Gaps) > 8 {
		t.Omitted.Gaps += uint64(len(t.Gaps) - 2)
		t.Gaps = []stepmodel.NativeObservationGap{t.Gaps[0], t.Gaps[len(t.Gaps)-1]}
		for i := range t.Sources {
			t.Sources[i].Unknown = true
		}
	}
	boundTimingIdentities(&t)
	// Reserve the diagnostic projection's bytes in the existing step/summary.
	budget := max(128, NativeTimingBytes-512-len(key))
	size := timingSize(t)
	for size > budget && trimTiming(&t) {
		size = timingSize(t)
	}
	if size > budget {
		t.Omitted.Attempts += uint64(len(t.Attempts))
		t.Omitted.Causes += uint64(len(t.Causes))
		t.Omitted.Gaps += uint64(len(t.Gaps))
		t = stepmodel.NativeTiming{WorkflowUID: t.WorkflowUID, Process: t.Process, Sequence: t.Sequence, Incomplete: true, Omitted: t.Omitted, Cutoff: t.Cutoff}
		t.Omitted.Identities++
		if timingSize(t) > budget {
			t.Process, t.Cutoff = "", nil
		}
	}
	if t.Omitted != (stepmodel.NativeOmissions{}) || t.Cutoff == nil || len(t.Gaps) > 0 {
		t.Incomplete = true
	}
	return t
}

func retainEnds[T any](values []T, limit int, omitted uint64) ([]T, uint64) {
	if len(values) <= limit {
		return values, omitted
	}
	first := (limit + 1) / 2
	kept := append(slices.Clone(values[:first]), values[len(values)-(limit-first):]...)
	return kept, omitted + uint64(len(values)-limit)
}

func timingSize(t stepmodel.NativeTiming) int {
	body, err := json.Marshal(t)
	if err != nil {
		return NativeTimingBytes + 1
	}
	return len(body)
}

func boundTimingIdentities(t *stepmodel.NativeTiming) {
	for _, identity := range []*string{&t.WorkflowUID, &t.Process} {
		if len(*identity) > 128 {
			*identity = ""
			t.Omitted.Identities++
		}
	}
	for i := range t.Attempts {
		a := &t.Attempts[i]
		a.Containers, t.Omitted.Containers = retainEnds(a.Containers, 4, t.Omitted.Containers)
		if len(a.NodeID)+len(a.NodeName)+len(a.AssignedNode)+len(a.PodUID)+len(a.PodName) > 512 {
			*a = stepmodel.NativeAttemptTiming{}
			t.Omitted.Identities++
		}
		for j := range a.Containers {
			if cpu := a.Containers[j].CPU; cpu != nil && !cpu.Valid() {
				a.Containers[j].CPU = nil
			}
			if len(a.Containers[j].Name) > 63 {
				a.Containers[j] = stepmodel.NativeContainerTiming{}
				t.Omitted.Containers++
			}
		}
	}
}

func trimTiming(t *stepmodel.NativeTiming) bool {
	for i := range t.Attempts {
		if len(t.Attempts[i].Containers) > 1 {
			c := t.Attempts[i].Containers
			t.Attempts[i].Containers = append(c[:1], c[2:]...)
			t.Omitted.Containers++
			return true
		}
	}
	if len(t.Causes) > 2 {
		dropTimingCause(t)
		return true
	}
	if len(t.Attempts) > 2 {
		t.Attempts = append(t.Attempts[:1], t.Attempts[2:]...)
		t.Omitted.Attempts++
		return true
	}
	if len(t.Gaps) > 2 {
		t.Gaps = append(t.Gaps[:1], t.Gaps[2:]...)
		t.Omitted.Gaps++
		for i := range t.Sources {
			t.Sources[i].Unknown = true
		}
		return true
	}
	if len(t.Causes) > 0 {
		dropTimingCause(t)
		return true
	}
	return false
}

// dropTimingCause gives up an ordinary start that is over before any other cause, then the middle history.
func dropTimingCause(t *stepmodel.NativeTiming) {
	index := slices.IndexFunc(t.Causes, func(c stepmodel.NativeCauseInterval) bool { return c.Cause == "startup" && !c.Open })
	if index < 0 {
		index = max(0, min(1, len(t.Causes)-2))
	}
	t.Causes = slices.Delete(t.Causes, index, index+1)
	t.Omitted.Causes++
}

// BoundNativeDetail retains a whole encoded message or only its digest/size.
func BoundNativeDetail(message string) NativeDetail {
	digest := sha256.Sum256([]byte(message))
	d := NativeDetail{Digest: hex.EncodeToString(digest[:]), Bytes: len(message), Message: message}
	if len(message) > NativeDetailBytes || !utf8.ValidString(message) {
		d.Message, d.NotRetained = "", true
		return d
	}
	body, err := json.Marshal(d)
	if err != nil || !utf8.ValidString(message) || len(body)+len(d.Digest) > NativeDetailBytes {
		d.Message, d.NotRetained = "", true
	}
	return d
}
