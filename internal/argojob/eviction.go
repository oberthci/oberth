package argojob

import (
	"regexp"
	"strings"

	"github.com/oberthci/oberth/internal/stepmodel"
)

const (
	detailEvicted               = "Pod was evicted."
	reasonScratchLimit          = "Scratch volume full"
	reasonContainerStorageLimit = "Container ephemeral storage limit"
	reasonPodStorageLimit       = "Pod ephemeral storage limit"
	reasonPlatformVolumeLimit   = "Platform volume full"
	evictionName                = `(` + stepmodel.EvictionNamePattern + `)`
	evictionQuantity            = `(` + stepmodel.EvictionLimitPattern + `)`
	evictionResource            = `(memory|ephemeral-storage|inodes|pids)`
	// Kubelet v1.35.7 eviction/helpers.go appends the evicted Pod's usage
	// and container usage after the pressure header. Check but discard it.
	evictionUsage = `(?:Threshold quantity: ` + evictionQuantity + `, available: ` + evictionQuantity + `\. )?` +
		`(?:Pod [a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])? was using ` + evictionQuantity + `, request is ` + evictionQuantity + `, has larger consumption of memory\. )?` +
		`(?:Container ` + evictionName + ` was using ` + evictionQuantity + `, request is ` + evictionQuantity + `, has larger consumption of ` + evictionResource + `\. )*`
)

var (
	evictionVolumeForm    = regexp.MustCompile(`^Usage of EmptyDir volume "` + evictionName + `" exceeds the limit "` + evictionQuantity + `"\. ?$`)
	evictionContainerForm = regexp.MustCompile(`^Container ` + evictionName + ` exceeded its local ephemeral storage limit "` + evictionQuantity + `"\. ?$`)
	evictionPodForm       = regexp.MustCompile(`^Pod ephemeral local storage usage exceeds the total limit of containers ` + evictionQuantity + `\. ?$`)
	evictionPressureForm  = regexp.MustCompile(`^The node was low on resource: ` + evictionResource + `\. ?` + evictionUsage + `$`)
	evictionAdmissionForm = regexp.MustCompile(`^Pod was rejected: The node had condition: \[(MemoryPressure|DiskPressure|PIDPressure)(?: (?:MemoryPressure|DiskPressure|PIDPressure))*\]\. ?$`)
)

// Parse only kubelet's complete eviction messages. Unrecognized text supplies no
// public values; node-pressure suffixes are checked but never retained.
func evictionDiagnosis(message string) diagnosis {
	d := diagnosis{reason: reasonEvicted, detail: detailEvicted, class: stepmodel.FailureUnknown,
		fact: &stepmodel.NativeDiagnostic{Cause: "eviction_other", Source: "pod"}}
	for _, form := range []struct {
		pattern       *regexp.Regexp
		cause, reason string
	}{
		{evictionVolumeForm, "emptydir_limit", reasonScratchLimit},
		{evictionContainerForm, "container_storage_limit", reasonContainerStorageLimit},
		{evictionPodForm, "pod_storage_limit", reasonPodStorageLimit},
	} {
		if match := form.pattern.FindStringSubmatch(message); match != nil {
			d.reason, d.class, d.fact.Cause = form.reason, stepmodel.FailureAuthor, form.cause
			d.fact.ResourceLimit = match[len(match)-1]
			if len(match) == 3 {
				d.fact.ResourceName = match[1]
			}
			if form.cause == "emptydir_limit" && strings.HasPrefix(d.fact.ResourceName, "oberth-") {
				d.reason, d.class, d.fact.Cause = reasonPlatformVolumeLimit, stepmodel.FailureInfrastructure, "platform_volume_limit"
			}
			return d
		}
	}
	return evictionPressure(d, message)
}

func evictionPressure(d diagnosis, message string) diagnosis {
	match := evictionPressureForm.FindStringSubmatch(message)
	if match == nil {
		match = evictionAdmissionForm.FindStringSubmatch(message)
	}
	if match == nil {
		return d
	}
	switch match[1] {
	case "memory", "MemoryPressure":
		d.reason = reasonMemoryPressure
	case "ephemeral-storage", "inodes", "DiskPressure":
		d.reason = reasonDiskPressure
	case "pids", "PIDPressure":
		d.reason = reasonPIDPressure
	}
	d.class, d.fact.Cause = stepmodel.FailureInfrastructure, pressureCause(d.reason)
	return d
}
