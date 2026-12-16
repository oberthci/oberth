package argojob_test

import (
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
)

func TestLogPreviewPendingReadiness(t *testing.T) {
	for _, after := range []bool{false, true} {
		t.Run(map[bool]string{false: "before open", true: "after open"}[after], func(t *testing.T) {
			f := liveResume(t)
			h := f.request.Hold
			entry := runlog.ContainerLog{Step: h.Step, NodeID: h.NodeID, PodName: h.PodName, PodUID: h.PodUID, Namespace: f.request.Binding.Workflow.Namespace, Container: "main", Main: true, State: runlog.Following}
			if after {
				f.pods.OnLogs = func() { f.pods.Object.Status.ContainerStatuses[0].Ready = false }
			} else {
				f.pods.Object.Status.ContainerStatuses[0].Ready = false
			}
			e := newTestExecutor(t, f.config)
			source, err := e.OpenLogPreview(t.Context(), f.request.Binding, entry, true)
			if source != nil {
				compositionOK(t, source.Close())
				t.Fatal("pending preview opened")
			}
			if !errors.As(err, new(argojob.ErrLogNotReady)) {
				t.Fatal("readiness was reported as transport failure", err)
			}
			refusal := publicerr.Classify(err)
			if refusal.Reason() != "Native execution is unavailable" || refusal.Remedy() != "Read the run status before retrying the operation." {
				t.Fatal("public readiness diagnostic changed", err)
			}
			f.pods.OnLogs = nil
			source, err = e.OpenLog(t.Context(), f.request.Binding, entry, false)
			compositionOK(t, err)
			compositionOK(t, source.Close())
		})
	}
}
