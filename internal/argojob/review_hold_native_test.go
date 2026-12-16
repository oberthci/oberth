package argojob_test

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"strings"
	"testing"
)

func TestReviewHoldDiscoveryDoesNotPublishPrivateNativeCause(t *testing.T) {
	f := liveResume(t)
	cause := apierrors.NewForbidden(schema.GroupResource{Resource: "pods/exec"}, "held", errors.New("private-policy-diagnostic-SENTINEL"))
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return cause }
	rows, err := newTestExecutor(t, f.config).Holds(t.Context(), f.request.Binding)
	if err != nil || len(rows) != 1 {
		t.Fatalf("hold discovery: %v count=%d", err, len(rows))
	}
	if strings.Contains(rows[0].Detail, "SENTINEL") {
		t.Fatal("hold availability publishes the private Kubernetes diagnostic")
	}
	err = newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
	p := publicerr.Classify(err)
	if !errors.Is(err, cause) || p.Reason() != "Hold status access denied" || !strings.Contains(p.Remedy(), "pods/exec") || strings.Contains(p.Error(), "SENTINEL") {
		t.Fatal("action lost operator diagnosis or exposed private cause", err)
	}
}
