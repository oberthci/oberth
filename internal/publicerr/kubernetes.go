package publicerr

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var nativeNameForm = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*$`)
var podSecurityForm = regexp.MustCompile(`violates PodSecurity "([^"\r\n]+)"`)
var podSecurityProfileForm = regexp.MustCompile(`^(?:baseline|restricted|privileged):(?:latest|v1\.[0-9]{1,3})$`)
var admissionPolicyForm = regexp.MustCompile(`ValidatingAdmissionPolicy ['"]([a-z0-9.-]+)['"]`)

// Kubernetes decodes API status and the SDK's exact preflight deadline outcome,
// retaining names only in the caller's scope.
// API messages and invalid field values are private, including on Secret errors.
func Kubernetes(cause error, visible func(kind, name string) bool) *Error {
	var status apierrors.APIStatus
	if !errors.As(cause, &status) {
		return kubernetesPreflightFailure(cause)
	}
	s := status.Status()
	kind, name := "Cluster", ""
	if s.Details != nil {
		kind = nativeKind(s.Details.Kind)
		name = s.Details.Name
	}
	if visible == nil || !visible(kind, name) || !NativeName(name) {
		name = ""
	}
	if policy, detail, owner := kubernetesPolicy(s.Message, visible); policy != "" {
		e := New(Forbidden, policy, "Correct the workload or ask the operator to review the named admission policy.", cause).WithOwner(owner)
		e.Detail = detail
		return e
	}
	if quotaName, owner, quota := Quota(s.Message); quota {
		if visible == nil || !visible("ResourceQuota", quotaName) {
			quotaName = ""
		}
		reason, detail := ObjectReason("ResourceQuota", quotaName, "exceeded")
		code := Forbidden
		if owner == OwnerAuthor {
			code = InvalidInput
		}
		if owner == OwnerInfrastructure {
			code = Unavailable
		}
		e := New(code, reason, QuotaRemedy(owner), cause).WithOwner(owner)
		e.Detail = detail
		return e
	}
	code, owner, state, remedy := kubernetesState(s)
	reason, detail := ObjectReason(kind, name, state)
	e := New(code, reason, remedy, cause).WithOwner(owner)
	e.Detail = detail
	return e
}

func kubernetesPreflightFailure(cause error) *Error {
	// client-go refuses the request before the context actually expires and
	// exposes no typed sentinel for this exact rate-limiter outcome.
	for ; cause != nil; cause = errors.Unwrap(cause) {
		if cause.Error() == "client rate limiter Wait returned an error: rate: Wait(n=1) would exceed context deadline" {
			return New(Unavailable, "Cluster API is busy", "Read the operation's state before retrying after API capacity recovers.", cause)
		}
	}
	return nil
}

// NativeName accepts bounded Kubernetes reference names, never values or messages.
func NativeName(name string) bool { return len(name) <= 253 && nativeNameForm.MatchString(name) }

// ObjectReason keeps the full authorized object in detail when a row cannot fit it.
func ObjectReason(kind, name, state string) (string, string) {
	full := kind + " " + state
	if name != "" {
		full = fmt.Sprintf("%s %q %s", kind, name, state)
	}
	reason := full
	if len(reason) > 40 {
		reason = kind + " " + state
	}
	return reason, full
}

func kubernetesPolicy(message string, visible func(string, string) bool) (string, string, Owner) {
	if profile := PodSecurityProfile(message); profile != "" {
		reason, _ := PodSecurityReason(profile)
		return reason, reason, OwnerAuthor
	}
	if match := admissionPolicyForm.FindStringSubmatch(message); match != nil && visible != nil && visible("AdmissionPolicy", match[1]) && NativeName(match[1]) {
		reason, detail := ObjectReason("AdmissionPolicy", match[1], "refused")
		return reason, detail, OwnerOperator
	}
	return "", "", ""
}

func nativeKind(kind string) string {
	switch strings.ToLower(strings.Split(kind, ".")[0]) {
	case "pod", "pods":
		return "Pod"
	case "workflow", "workflows":
		return "Workflow"
	case "cronworkflow", "cronworkflows":
		return "CronWorkflow"
	case "namespace", "namespaces":
		return "Namespace"
	case "secret", "secrets":
		return "Secret"
	case "configmap", "configmaps":
		return "ConfigMap"
	case "serviceaccount", "serviceaccounts":
		return "ServiceAccount"
	case "persistentvolumeclaim", "persistentvolumeclaims":
		return "PVC"
	case "priorityclass", "priorityclasses":
		return "PriorityClass"
	case "service", "services":
		return "Service"
	default:
		return nativeWorkloadKind(kind)
	}
}

func nativeWorkloadKind(kind string) string {
	switch strings.ToLower(strings.Split(kind, ".")[0]) {
	case "resourcequota", "resourcequotas":
		return "ResourceQuota"
	case "limitrange", "limitranges":
		return "LimitRange"
	case "deployment", "deployments":
		return "Deployment"
	case "statefulset", "statefulsets":
		return "StatefulSet"
	case "job", "jobs":
		return "Job"
	case "role", "roles", "rolebinding", "rolebindings", "clusterrole", "clusterroles", "clusterrolebinding", "clusterrolebindings":
		return "RBAC policy"
	case "runtimeclass", "runtimeclasses":
		return "RuntimeClass"
	case "storageclass", "storageclasses":
		return "StorageClass"
	case "validatingadmissionpolicy", "validatingadmissionpolicies":
		return "AdmissionPolicy"
	case "customresourcedefinition", "customresourcedefinitions":
		return "CRD"
	default:
		return "Cluster object"
	}
}

func kubernetesState(s meta.Status) (Code, Owner, string, string) {
	switch s.Reason {
	case meta.StatusReasonNotFound:
		return NotFound, OwnerOperator, "not found", "Correct the reference or ask the operator to restore this object."
	case meta.StatusReasonForbidden:
		return Forbidden, OwnerOperator, "access denied", "Ask the operator to review this object's permissions and admission policy."
	case meta.StatusReasonUnauthorized:
		return Forbidden, OwnerOperator, "authentication refused", "Ask the operator to restore cluster credentials before trying again."
	case meta.StatusReasonInvalid, meta.StatusReasonBadRequest:
		return InvalidInput, OwnerAuthor, "invalid", "Correct the named object in the workflow or installation configuration."
	case meta.StatusReasonAlreadyExists, meta.StatusReasonConflict:
		return Conflict, OwnerOperator, "changed or exists", "Read the current object before deciding whether to repeat the operation."
	case meta.StatusReasonTooManyRequests, meta.StatusReasonTimeout, meta.StatusReasonServerTimeout, meta.StatusReasonServiceUnavailable, meta.StatusReasonInternalError:
		return Unavailable, OwnerInfrastructure, "temporarily unavailable", "Read the operation's current state before retrying after cluster recovery."
	default:
		return kubernetesStatusCode(s.Code)
	}
}

func kubernetesStatusCode(code int32) (Code, Owner, string, string) {
	if code >= 500 {
		return Unavailable, OwnerInfrastructure, "temporarily unavailable", "Read the operation's current state before retrying after cluster recovery."
	}
	if code == 406 || code == 413 || code == 415 {
		return InvalidInput, OwnerAuthor, "request unsupported", "Correct the request format or size before trying again."
	}
	return Forbidden, OwnerOperator, "request refused", "Ask the operator to check the cluster API and supported request before trying again."
}

// PodSecurityReason accepts only Kubernetes' finite profile and version syntax.
func PodSecurityReason(profile string) (string, bool) {
	if !podSecurityProfileForm.MatchString(profile) {
		return "", false
	}
	return fmt.Sprintf("PodSecurity %q refused", profile), true
}

// PodSecurityProfile extracts the named standard profile, never a violation's values.
func PodSecurityProfile(message string) string {
	match := podSecurityForm.FindStringSubmatch(message)
	if match == nil {
		return ""
	}
	if _, ok := PodSecurityReason(match[1]); ok {
		return match[1]
	}
	return ""
}
