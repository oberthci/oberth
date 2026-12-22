package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestCreateRejectedReplyWithAbsentWorkflowIsFinal(t *testing.T) {
	t.Parallel()
	resource := schema.GroupResource{Group: "argoproj.io", Resource: "workflows"}
	for _, cause := range []error{
		apierrors.NewInternalError(errors.New("failed calling webhook fixture-hook: no endpoints available")),
		apierrors.NewServiceUnavailable("API unavailable"),
		apierrors.NewTooManyRequests("retry later", 1),
		apierrors.NewConflict(resource, "run", errors.New("concurrent write")),
		apierrors.NewForbidden(resource, "run", errors.New("exceeded quota: builds")),
		apierrors.NewForbidden(resource, "run", errors.New("namespace is being terminated")),
		&apierrors.StatusError{ErrStatus: meta.Status{Reason: meta.StatusReasonForbidden, Code: 403, Message: "cannot create resource while closing", Details: &meta.StatusDetails{Causes: []meta.StatusCause{{Type: core.NamespaceTerminatingCause}}}}},
		&apierrors.StatusError{ErrStatus: meta.Status{Reason: meta.StatusReasonTooManyRequests, Code: 429, Message: `admission webhook "policy" denied the request`, Details: &meta.StatusDetails{Causes: []meta.StatusCause{{Type: meta.CauseTypeForbidden}}}}},
	} {
		for _, wrapped := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/wrapped=%v", apierrors.ReasonForError(cause), wrapped), func(t *testing.T) {
				p, e, native := fixture(t)
				if wrapped {
					cause = fmt.Errorf("native client: %w", cause)
				}
				native.CreateError = cause
				b, err := e.Create(t.Context(), p)
				if !publicerr.Permanent(err) || !errors.Is(err, cause) || b.Workflow.UID != "" || native.Posts != 1 || native.Gets != 1 {
					t.Fatal("rejected create left pending or repeated", b, err, native.Posts, native.Gets)
				}
				public := publicerr.Classify(err)
				if public.Reason() != "Workflow creation failed" || public.Remedy() != "Push a new commit with -o oberth.run=1." || public.Detail != cause.Error() {
					t.Fatal("create cause or next move was lost", public)
				}
			})
		}
	}
}

func TestCreateRejectedReplyAdoptsExistingWorkflow(t *testing.T) {
	t.Parallel()
	p, e, native := fixture(t)
	native.CreateError = apierrors.NewInternalError(errors.New("create reply failed"))
	native.BeforeCreate = func(w *wf.Workflow) {
		native.Object = w.DeepCopy()
		native.Object.UID = "created-uid"
	}
	b, err := e.Create(t.Context(), p)
	if err != nil || b.Workflow.UID != "created-uid" || native.Posts != 1 || native.Gets != 1 {
		t.Fatal("received error discarded an existing execution", b, err, native.Posts, native.Gets)
	}
}

func TestCreateLostReplyWithAbsentWorkflowRemainsUncertain(t *testing.T) {
	t.Parallel()
	resource := schema.GroupResource{Group: "argoproj.io", Resource: "workflows"}
	for _, cause := range []error{
		apierrors.NewTimeoutError("reply lost", 1),
		apierrors.NewServerTimeout(resource, "create", 1),
		io.EOF, io.ErrUnexpectedEOF, context.Canceled, context.DeadlineExceeded,
	} {
		t.Run(cause.Error(), func(t *testing.T) {
			p, e, native := fixture(t)
			native.CreateError = cause
			b, err := e.Create(t.Context(), p)
			if err == nil || publicerr.Permanent(err) || b.Workflow.UID != "" || native.Posts != 1 || native.Gets != 1 {
				t.Fatal("an unanswered create was treated as a refusal", b, err, native.Posts, native.Gets)
			}
		})
	}
}
