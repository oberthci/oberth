package installer

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const liveObjectAttempts = 3

type listedUpdate[T meta.Object] struct {
	read  func(context.Context) (T, error)
	write func(context.Context, T) error
	owned func(T) bool
}

// Retry only a rejected optimistic write, against the same object and owner.
// A fresh version is required for 422: other invalid requests are not races.
func updateListedObject[T meta.Object](ctx context.Context, listed T, operation listedUpdate[T]) error {
	current := listed
	var last error
	for range liveObjectAttempts {
		if err := checkListedObject(ctx, listed, current, operation.owned); err != nil {
			return err
		}
		last = operation.write(ctx, current)
		if last == nil || !liveObjectConflict(last) {
			return last
		}
		fresh, err := operation.read(ctx)
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := checkListedObject(ctx, listed, fresh, operation.owned); err != nil {
			return err
		}
		if fresh.GetResourceVersion() == current.GetResourceVersion() && !apierrors.IsNotFound(last) {
			return last
		}
		current = fresh
	}
	return last
}

func liveObjectConflict(err error) bool {
	return apierrors.IsConflict(err) || apierrors.IsInvalid(err) || apierrors.IsNotFound(err)
}

func checkListedObject[T meta.Object](ctx context.Context, listed, current T, owned func(T) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if listed.GetUID() != current.GetUID() {
		return fmt.Errorf("object UID changed")
	}
	if listed.GetNamespace() != current.GetNamespace() || listed.GetName() != current.GetName() || !owned(current) {
		return fmt.Errorf("object ownership changed")
	}
	return nil
}
