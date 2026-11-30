package argojob

import (
	"regexp"

	"github.com/oberthci/oberth/internal/stepmodel"
)

const (
	reasonScratchLimit          = "Scratch volume full"
	reasonContainerStorageLimit = "Container ephemeral storage limit"
	reasonPodStorageLimit       = "Pod ephemeral storage limit"
)

// Parse only kubelet's complete limit messages. Unrecognized text supplies no
// public values; node-pressure suffixes are checked but never retained.
func evictionDiagnosis(message string) diagnosis {
	d := diagnosis{reason: reasonEvicted, detail: "Pod was evicted.", class: stepmodel.FailureUnknown,
		fact: &stepmodel.NativeDiagnostic{Cause: "eviction_other", Source: "pod"}}
	name := `(` + stepmodel.EvictionNamePattern + `)`
	quantity := `(` + stepmodel.EvictionLimitPattern + `)`
	for _, form := range []struct{ pattern, cause, reason string }{
		{`Usage of EmptyDir volume "` + name + `" exceeds the limit "` + quantity + `"\. ?`, "emptydir_limit", reasonScratchLimit},
		{`Container ` + name + ` exceeded its local ephemeral storage limit "` + quantity + `"\. ?`, "container_storage_limit", reasonContainerStorageLimit},
		{`Pod ephemeral local storage usage exceeds the total limit of containers ` + quantity + `\. ?`, "pod_storage_limit", reasonPodStorageLimit},
	} {
		if match := regexp.MustCompile(`^` + form.pattern + `$`).FindStringSubmatch(message); match != nil {
			d.reason, d.class, d.fact.Cause = form.reason, stepmodel.FailureAuthor, form.cause
			d.fact.ResourceLimit = match[len(match)-1]
			if len(match) == 3 {
				d.fact.ResourceName = match[1]
			}
			return d
		}
	}
	return evictionPressure(d, message, name, quantity)
}

func evictionPressure(d diagnosis, message, name, quantity string) diagnosis {
	resource := `(memory|ephemeral-storage|inodes|pids)`
	// Some kubelets include usage facts after the pressure header. Those facts
	// may name unrelated workloads, so capture only the fixed resource class.
	suffix := `(?:Threshold quantity: ` + quantity + `, available: ` + quantity + `\. )?` +
		`(?:Pod [a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])? was using ` + quantity + `, request is ` + quantity + `, has larger consumption of memory\. )?` +
		`(?:Container ` + name + ` was using ` + quantity + `, request is ` + quantity + `, has larger consumption of ` + resource + `\. )*`
	match := regexp.MustCompile(`^The node was low on resource: ` + resource + `\. ?` + suffix + `$`).FindStringSubmatch(message)
	if match == nil {
		return d
	}
	switch match[1] {
	case "memory":
		d.reason = reasonMemoryPressure
	case "ephemeral-storage", "inodes":
		d.reason = reasonDiskPressure
	case "pids":
		d.reason = reasonPIDPressure
	}
	d.class, d.fact.Cause = stepmodel.FailureInfrastructure, pressureCause(d.reason)
	return d
}
