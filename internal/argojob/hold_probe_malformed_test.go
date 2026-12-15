package argojob

import (
	"errors"
	"testing"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestHoldProbeEndedMalformedTaskRepliesRemainErrors(t *testing.T) {
	for _, message := range []string{
		`error executing command in container: failed to exec in container: failed to create exec "exec-id": task  not found`,
		`error executing command in container: failed to exec in container: failed to create exec : task task-id not found`,
	} {
		t.Run(message, func(t *testing.T) {
			f := newAmbiguousProbe(t)
			f.e.config.Cache = endedProbeCache{pod: &core.Pod{
				ObjectMeta: meta.ObjectMeta{UID: types.UID(f.candidate.key.uid)},
				Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{
					Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}},
				}}},
			}}
			failure := apierrors.NewInternalError(errors.New(message))
			f.probe(t, failure, "ERROR")
			f.probe(t, failure, "ERROR")
		})
	}
}
