package service

import (
	"fmt"
	"regexp"

	"github.com/oberthci/oberth/internal/stepmodel"
)

var (
	evictionNameForm  = regexp.MustCompile(`^` + stepmodel.EvictionNamePattern + `$`)
	evictionLimitForm = regexp.MustCompile(`^` + stepmodel.EvictionLimitPattern + `$`)
)

func evictionDetail(d *stepmodel.NativeDiagnostic) (string, *stepmodel.NativeDiagnostic, bool) {
	copy := &stepmodel.NativeDiagnostic{Cause: "eviction_other", Source: "pod"}
	fallback := "Pod was evicted. Inspect the pipeline's resource limits and ask an operator to check node health."
	detail := ""
	switch d.Cause {
	case "emptydir_limit":
		if evictionValuesValid(d) {
			detail = fmt.Sprintf("Volume %s exceeded sizeLimit %s.\nRaise its sizeLimit in the pipeline YAML, or write less to it.", d.ResourceName, d.ResourceLimit)
		}
	case "platform_volume_limit":
		if evictionValuesValid(d) {
			detail = fmt.Sprintf("Platform volume %s exceeded sizeLimit %s.\nAsk an operator to check the platform volume limit and usage.", d.ResourceName, d.ResourceLimit)
		}
	case "container_storage_limit":
		if evictionValuesValid(d) {
			detail = fmt.Sprintf("Container %s exceeded ephemeral-storage limit %s.\nRaise its ephemeral-storage limit in the pipeline YAML, or write less to disk.", d.ResourceName, d.ResourceLimit)
		}
	case "pod_storage_limit":
		if evictionValuesValid(d) {
			detail = fmt.Sprintf("Pod exceeded the total container ephemeral-storage limit %s.\nRaise container ephemeral-storage limits in the pipeline YAML, or write less to disk.", d.ResourceLimit)
		}
	case "eviction_other":
	default:
		return "", nil, false
	}
	if detail == "" {
		return fallback, copy, true
	}
	copy.Cause, copy.ResourceName, copy.ResourceLimit = d.Cause, d.ResourceName, d.ResourceLimit
	return detail, copy, true
}

func evictionValuesValid(d *stepmodel.NativeDiagnostic) bool {
	if d.Cause == "pod_storage_limit" {
		return d.ResourceName == "" && evictionLimitForm.MatchString(d.ResourceLimit)
	}
	return evictionNameForm.MatchString(d.ResourceName) && evictionLimitForm.MatchString(d.ResourceLimit)
}
