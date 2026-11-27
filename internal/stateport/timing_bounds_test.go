package stateport

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeTimingRetainsWholeBoundedEvidence(t *testing.T) {
	t.Parallel()
	value := stepmodel.NativeTiming{WorkflowUID: "own", Process: "process", Cutoff: new(time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)), Sources: []stepmodel.NativeCoverage{{Source: "pod", Healthy: true}}}
	for i := range 9 {
		value.Attempts = append(value.Attempts, stepmodel.NativeAttemptTiming{NodeID: strings.Repeat("n", i+1), Containers: []stepmodel.NativeContainerTiming{{Name: "main"}}})
		value.Causes = append(value.Causes, stepmodel.NativeCauseInterval{Cause: "image", Source: "pod", Epoch: uint64(i + 1)})
		value.Gaps = append(value.Gaps, stepmodel.NativeObservationGap{Source: "pod", From: new(time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC))})
	}
	bounded := BoundNativeTiming(value, "build")
	assertTimingBounds(t, bounded)
	if bounded.Attempts[0].NodeID != "n" || bounded.Attempts[len(bounded.Attempts)-1].NodeID != strings.Repeat("n", 9) {
		t.Fatal("first/latest identities were cut", bounded.Attempts)
	}
	bounded.Attempts[0].NodeID = "changed"
	if value.Attempts[0].NodeID != "n" {
		t.Fatal("bounding mutated its caller")
	}
}

func TestNativeDictionaryKeepsWholeMessageOrMetadata(t *testing.T) {
	t.Parallel()
	for _, message := range []string{"whole short message", strings.Repeat("\"", NativeDetailBytes), strings.Repeat("界", NativeDetailBytes)} {
		detail := BoundNativeDetail(message)
		body, err := json.Marshal(detail)
		if err != nil || len(body)+len(detail.Digest) > NativeDetailBytes || detail.Bytes != len(message) || len(detail.Digest) != 64 {
			t.Fatal("dictionary bound", detail, err)
		}
		if detail.NotRetained {
			if detail.Message != "" {
				t.Fatal("message prefix retained")
			}
		} else if detail.Message != message {
			t.Fatal("message truncated")
		}
	}
}

func assertTimingBounds(t *testing.T, value stepmodel.NativeTiming) {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil || len(body)+len("build")+512 > NativeTimingBytes || len(value.Attempts) > 4 || len(value.Causes) > 8 || len(value.Gaps) > 8 || !value.Incomplete || value.Omitted.Attempts == 0 || value.Omitted.Gaps == 0 {
		t.Fatal("receipt escaped budget", len(body), value, err)
	}
}
