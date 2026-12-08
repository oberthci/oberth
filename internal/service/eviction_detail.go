package service

import "github.com/oberthci/oberth/internal/stepmodel"

func evictionDetail(d *stepmodel.NativeDiagnostic) (string, *stepmodel.NativeDiagnostic, bool) {
	// ResourceName and ResourceLimit originate in native prose, not owned API fields.
	// Keep the fixed diagnosis and remedy; raw evidence has its own admin boundary.
	detail := ""
	switch d.Cause {
	case "emptydir_limit":
		detail = "A scratch volume exceeded its sizeLimit.\nRaise its sizeLimit in the pipeline YAML, or write less to it."
	case "platform_volume_limit":
		detail = "A platform volume exceeded its sizeLimit.\nAsk an operator to check the platform volume limit and usage."
	case "container_storage_limit":
		detail = "A container exceeded its ephemeral-storage limit.\nRaise its ephemeral-storage limit in the pipeline YAML, or write less to disk."
	case "pod_storage_limit":
		detail = "Pod exceeded the total container ephemeral-storage limit.\nRaise container ephemeral-storage limits in the pipeline YAML, or write less to disk."
	case "eviction_other":
		detail = "Pod was evicted. Inspect the pipeline's resource limits and ask an operator to check node health."
	default:
		return "", nil, false
	}
	return detail, &stepmodel.NativeDiagnostic{Cause: d.Cause, Source: "pod"}, true
}
