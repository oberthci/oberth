package installer

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/kubeconfig"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	typedapps "k8s.io/client-go/kubernetes/typed/apps/v1"
	"k8s.io/utils/clock"
)

type boundedRolloutClient struct {
	kubernetes.Interface
	apps boundedRolloutApps
}

func (c boundedRolloutClient) AppsV1() typedapps.AppsV1Interface { return c.apps }

type boundedRolloutApps struct {
	typedapps.AppsV1Interface
	deployments boundedRolloutDeployments
}

func (a boundedRolloutApps) Deployments(string) typedapps.DeploymentInterface { return a.deployments }

type boundedRolloutDeployments struct {
	typedapps.DeploymentInterface
	deployment *appsv1.Deployment
	stallAt    time.Time
	progressAt time.Time
	completed  bool
	reads      *int
}

func (d boundedRolloutDeployments) Get(ctx context.Context, _ string, _ metav1.GetOptions) (*appsv1.Deployment, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d.reads != nil {
		(*d.reads)++
		if *d.reads%2 == 0 {
			// Each endpoint success checks the image with a separate Deployment read.
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	if !d.stallAt.IsZero() && !(clock.RealClock{}).Now().Before(d.stallAt) {
		// Match kubeconfig.Open's ordinary 30-second API request timeout.
		request, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		<-request.Done()
		return nil, request.Err()
	}
	fresh := d.deployment.DeepCopy()
	if !d.progressAt.IsZero() && !(clock.RealClock{}).Now().Before(d.progressAt) {
		fresh.Status.Conditions[0].LastUpdateTime = metav1.NewTime(d.progressAt)
		if d.completed {
			fresh.Status.Conditions[0].Reason = "NewReplicaSetAvailable"
		}
	}
	return fresh, nil
}

func TestRolloutDeadlineBoundsDeploymentRead(t *testing.T) {
	for _, tc := range []struct{ stall, budget time.Duration }{
		{30 * time.Second, 2 * time.Minute}, {40 * time.Second, 2 * time.Minute}, {30 * time.Second, 35 * time.Second},
	} {
		t.Run(tc.stall.String()+"/"+tc.budget.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				timeline := clock.RealClock{}
				started := timeline.Now()
				seconds := int32(40)
				d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "oberth", Generation: 2}, Spec: appsv1.DeploymentSpec{ProgressDeadlineSeconds: &seconds}, Status: appsv1.DeploymentStatus{ObservedGeneration: 2, Conditions: []appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionTrue, Reason: "ReplicaSetUpdated", LastUpdateTime: metav1.NewTime(started)}}}}
				e := Engine{Now: timeline.Now, Cluster: kubeconfig.Target{Client: boundedRolloutClient{apps: boundedRolloutApps{deployments: boundedRolloutDeployments{deployment: d, stallAt: started.Add(tc.stall)}}}}, CheckEndpoint: func(ctx context.Context, _ Profile) error { <-ctx.Done(); return NewProblem("tls", ctx.Err(), "") }}
				ctx, cancel := context.WithTimeout(t.Context(), tc.budget)
				defer cancel()
				err := e.waitReady(ctx, Profile{}, "", &serverRollout{namespace: "oberth", started: started})
				elapsed := timeline.Since(started)
				want := min(40*time.Second, tc.budget)
				native := strings.Contains(err.Error(), "progress deadline")
				if !errors.Is(err, context.DeadlineExceeded) || elapsed != want || native != (want == 40*time.Second) {
					t.Fatalf("rollout bound/cause lost: elapsed=%v want=%v error=%v", elapsed, want, err)
				}
			})
		})
	}
}

func TestRolloutObservesProgressDuringLastProbe(t *testing.T) {
	for _, tc := range []struct {
		progress  time.Duration
		completed bool
		imageRead bool
	}{
		{35 * time.Second, false, false}, {35 * time.Second, true, false},
		{35 * time.Second, false, true},
		{39900 * time.Millisecond, false, false}, {39900 * time.Millisecond, true, false},
	} {
		name := tc.progress.String()
		if tc.completed {
			name += "/completed"
		}
		if tc.imageRead {
			name += "/image-read"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				progressDuringProbe(t, tc.progress, tc.completed, tc.imageRead)
			})
		})
	}
}

func progressDuringProbe(t *testing.T, progress time.Duration, completed, imageRead bool) {
	t.Helper()
	timeline := clock.RealClock{}
	started := timeline.Now()
	seconds := int32(40)
	d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "oberth", Generation: 2}, Spec: appsv1.DeploymentSpec{ProgressDeadlineSeconds: &seconds}, Status: appsv1.DeploymentStatus{ObservedGeneration: 2, Conditions: []appsv1.DeploymentCondition{{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionTrue, Reason: "ReplicaSetUpdated", LastUpdateTime: metav1.NewTime(started)}}}}
	reader := boundedRolloutDeployments{deployment: d, progressAt: started.Add(progress), completed: completed}
	if imageRead {
		reader.reads = new(int)
	}
	e := Engine{Now: timeline.Now, Cluster: kubeconfig.Target{Client: boundedRolloutClient{apps: boundedRolloutApps{deployments: reader}}}, CheckEndpoint: func(ctx context.Context, _ Profile) error {
		if imageRead {
			return nil
		}
		<-ctx.Done()
		return NewProblem("tls", ctx.Err(), "")
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	err := e.waitReady(ctx, Profile{}, "", &serverRollout{namespace: "oberth", started: started})
	want := progress + 40*time.Second
	if completed {
		want = 80 * time.Second
	}
	if err == nil || !errors.Is(err, context.DeadlineExceeded) || timeline.Since(started) != want || strings.Contains(err.Error(), "progress deadline") == completed {
		t.Fatalf("fresh native progress ignored: elapsed=%v want=%v error=%v", timeline.Since(started), want, err)
	}
}
