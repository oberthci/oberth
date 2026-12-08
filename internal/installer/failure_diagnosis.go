package installer

import (
	"errors"
	"slices"
	"strings"
	"syscall"

	"github.com/oberthci/oberth/internal/publicerr"
)

func genericProblem(code string) bool {
	switch code {
	case "cluster", "chart", "backup", "upgrade-failed", "upgrade-schema-failed":
		return true
	}
	return false
}

// installationDiagnosis reports whether it decoded a Kubernetes diagnosis.
func installationDiagnosis(code string, cause error) (*publicerr.Error, bool) {
	if cause == nil {
		return nil, false
	}
	var public *publicerr.Error
	// This client uses the operator's own cluster authority, not a server's
	// broader identity. Only names returned for that operator's request are kept.
	cluster := publicerr.Kubernetes(cause, func(string, string) bool { return true })
	if errors.As(cause, &public) {
		return publicerr.Classify(cause), cluster != nil
	}
	if cluster != nil {
		if !cluster.Retryable() {
			cluster = cluster.WithOwner(publicerr.OwnerOperator)
		}
		return cluster, true
	}
	if genericProblem(code) {
		e := publicerr.Dependency("Installation", cause)
		if e.Owner() == publicerr.OwnerInvariant {
			p := problems()[code]
			return publicerr.New(publicerr.InvalidInput, p.Reason, p.Remedy, cause).WithOwner(publicerr.OwnerOperator), false
		}
		return e, false
	}
	return nil, false
}

func problemDetail(cause error, detail string) string {
	if cause == nil {
		return detail
	}
	safe := "Native diagnostic withheld; inspect the operation's status and operator logs."
	var p *Problem
	var public *publicerr.Error
	var kernel syscall.Errno
	switch {
	case errors.As(cause, &p):
		safe = p.Reason + "\n" + p.Remedy
	case errors.As(cause, &public):
		safe = publicerr.Classify(cause).Error()
	case errors.As(cause, &kernel):
		safe = strings.Join(kernelDetails(cause), "\n")
	default:
		if e := publicerr.Kubernetes(cause, func(string, string) bool { return true }); e != nil {
			safe = e.Detail
		}
	}
	if detail == "" {
		return safe
	}
	return strings.ReplaceAll(detail, cause.Error(), safe)
}

func kernelDetails(cause error) []string {
	if joined, ok := cause.(interface{ Unwrap() []error }); ok {
		var result []string
		for _, child := range joined.Unwrap() {
			result = append(result, kernelDetails(child)...)
		}
		slices.Sort(result)
		return slices.Compact(result)
	}
	if wrapper, ok := cause.(interface{ Unwrap() error }); ok {
		return kernelDetails(wrapper.Unwrap())
	}
	var kernel syscall.Errno
	if errors.As(cause, &kernel) {
		return []string{kernel.Error()}
	}
	return nil
}

func problemOwnership(code string) (publicerr.Code, publicerr.Owner) {
	switch code {
	case "wiring":
		return publicerr.Invariant, publicerr.OwnerInvariant
	case "starting", "connect", "timeout", "chart-timeout", "version-timeout":
		return publicerr.Unavailable, publicerr.OwnerInfrastructure
	default:
		return publicerr.InvalidInput, publicerr.OwnerOperator
	}
}
