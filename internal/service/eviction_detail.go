package service

import (
	"fmt"
	"regexp"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func evictionDetail(d *stepmodel.NativeDiagnostic) (string, *stepmodel.NativeDiagnostic) {
	copy := &stepmodel.NativeDiagnostic{Cause: "eviction_other", Source: "pod"}
	fallback := "Pod was evicted. Inspect the pipeline's resource limits and ask an operator to check node health."
	nameOK := regexp.MustCompile(`^` + stepmodel.EvictionNamePattern + `$`).MatchString(d.ResourceName)
	limitOK := regexp.MustCompile(`^` + stepmodel.EvictionLimitPattern + `$`).MatchString(d.ResourceLimit)
	detail := ""
	switch d.Cause {
	case "emptydir_limit":
		if nameOK && limitOK {
			detail = fmt.Sprintf("Volume %s exceeded sizeLimit %s.\nRaise its sizeLimit in the pipeline YAML, or write less to it.", d.ResourceName, d.ResourceLimit)
		}
	case "container_storage_limit":
		if nameOK && limitOK {
			detail = fmt.Sprintf("Container %s exceeded ephemeral-storage limit %s.\nRaise its ephemeral-storage limit in the pipeline YAML, or write less to disk.", d.ResourceName, d.ResourceLimit)
		}
	case "pod_storage_limit":
		if d.ResourceName == "" && limitOK {
			detail = fmt.Sprintf("Pod exceeded the total container ephemeral-storage limit %s.\nRaise container ephemeral-storage limits in the pipeline YAML, or write less to disk.", d.ResourceLimit)
		}
	}
	if detail == "" {
		return fallback, copy
	}
	copy.Cause, copy.ResourceName, copy.ResourceLimit = d.Cause, d.ResourceName, d.ResourceLimit
	return detail, copy
}
