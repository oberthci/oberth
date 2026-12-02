package argojob_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runlog"
)

func TestVerifiedHeldContainerLogIsReadableBeforeInspection(t *testing.T) {
	f := liveResume(t)
	e := argojob.New(f.config)
	holds, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	if len(holds) != 1 || holds[0].State != "held" || holds[0].OriginalExit != 7 {
		t.Fatal("fixture did not establish the failed native hold", holds)
	}
	h := holds[0]
	entry := runlog.ContainerLog{NodeID: h.NodeID, PodName: h.PodName, PodUID: h.PodUID, Namespace: f.request.Binding.Workflow.Namespace, Container: "main", Main: true, State: runlog.Following}
	source, err := e.OpenLog(t.Context(), f.request.Binding, entry, false)
	compositionOK(t, err)
	defer func() { compositionOK(t, source.Close()) }()
	body, meta, err := runlog.ReadLive(t.Context(), source, runlog.Filter{Limit: 1})
	if err != nil || string(body) != "container output\n" || !meta.Follow || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("verified held output required an inspection or resume", string(body), meta, err)
	}
}
