package main

import (
	"context"
	"fmt"

	"github.com/oberthci/oberth/internal/admissioncontract"
	auth "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// The same caller credential authorizes and reads the exact class. There is no
// list, administrative client, impersonation, or fallback after denial.
func (o *serverOwners) admissionObject(ctx context.Context, ref admissioncontract.ClusterReference) error {
	attributes := &auth.ResourceAttributes{Verb: "get", Name: ref.Name}
	switch ref.Kind {
	case "PriorityClass":
		attributes.Group, attributes.Resource = "scheduling.k8s.io", "priorityclasses"
	case "StorageClass":
		attributes.Group, attributes.Resource = "storage.k8s.io", "storageclasses"
	default:
		return fmt.Errorf("unsupported admission object kind %q", ref.Kind)
	}
	review, err := o.cluster.Kube.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &auth.SelfSubjectAccessReview{Spec: auth.SelfSubjectAccessReviewSpec{ResourceAttributes: attributes}}, meta.CreateOptions{})
	if err != nil {
		return err
	}
	if review.Status.EvaluationError != "" {
		return fmt.Errorf("class read authorization failed: %s", review.Status.EvaluationError)
	}
	if !review.Status.Allowed || review.Status.Denied {
		return apierrors.NewForbidden(schema.GroupResource{Group: attributes.Group, Resource: attributes.Resource}, ref.Name, fmt.Errorf("class is outside caller visibility"))
	}
	switch ref.Kind {
	case "PriorityClass":
		_, err = o.cluster.Kube.SchedulingV1().PriorityClasses().Get(ctx, ref.Name, meta.GetOptions{})
	case "StorageClass":
		_, err = o.cluster.Kube.StorageV1().StorageClasses().Get(ctx, ref.Name, meta.GetOptions{})
	}
	return err
}
