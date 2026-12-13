package installer

import (
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

type finalizerProgress struct {
	updated   int
	uncertain bool
}

func (p *finalizerProgress) record(err error) {
	if err == nil {
		p.updated++
		p.uncertain = false
		return
	}
	var status apierrors.APIStatus
	p.uncertain = true
	if errors.As(err, &status) {
		code := status.Status().Code
		p.uncertain = code < 400 || code >= 500 || code == 408
	}
}

func (p *finalizerProgress) failure(step, object string, cause error) error {
	detail := fmt.Sprintf("Step: %s\nObject: %s\nCause: %s\nChanges: %d objects confirmed updated.", step, object, cause, p.updated)
	if p.uncertain {
		detail += "\nThe failed request may also have applied."
	}
	return described("finalizers", cause, detail)
}

func maintenanceProblems(catalogue map[string]Problem) map[string]Problem {
	catalogue["finalizers"] = Problem{Reason: "Finalizer release stopped.", Remedy: "Correct the reported cause, then repeat the command."}
	catalogue["rollback-stopped"] = Problem{Reason: "Rollback stopped.", Remedy: "Correct the reported cause, then repeat oberth rollback --yes."}
	return catalogue
}
