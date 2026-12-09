package installer

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/kubeconfig"
	"k8s.io/client-go/kubernetes/fake"
)

type restoreReadinessChart struct{}

func (restoreReadinessChart) Read(context.Context, string) (History, error) { return History{}, nil }
func (restoreReadinessChart) Preview(context.Context, ChartRequest) error   { return nil }
func (restoreReadinessChart) Apply(context.Context, ChartRequest) error     { return nil }

func TestRestoreFinishKeepsTLSRefusal(t *testing.T) {
	t.Parallel()
	refusal := NewProblem("tls", nil, "untrusted certificate")
	checks := 0
	e := &Engine{Charts: restoreReadinessChart{}, Cluster: kubeconfig.Target{Client: fake.NewClientset()}, CheckEndpoint: func(context.Context, Profile) error { checks++; return refusal }, Pause: func(context.Context) error { t.Fatal("restore retried TLS refusal"); return nil }}
	_, err := e.finishRestore(t.Context(), &Plan{}, Profile{Namespace: "oberth"}, "")
	if !errors.Is(err, refusal) || checks != 1 {
		t.Fatal("restore readiness changed", err, checks)
	}
}
