package service

import (
	"fmt"
	"strings"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func schedulingDeadlineDetail(d *stepmodel.NativeDiagnostic) (string, *stepmodel.NativeDiagnostic) {
	copy := &stepmodel.NativeDiagnostic{Cause: d.Cause, Source: d.Source}
	detail := "The native deadline expired before any container started."
	if d.WaitSeconds != nil && *d.WaitSeconds >= 0 {
		copy.WaitSeconds = new(*d.WaitSeconds)
		detail += fmt.Sprintf("\nWaited %d seconds for scheduling.", *d.WaitSeconds)
	} else {
		detail += "\nScheduling wait duration unavailable."
	}
	requests := []string{}
	if evictionLimitForm.MatchString(d.CPURequest) {
		copy.CPURequest = d.CPURequest
		requests = append(requests, "CPU "+d.CPURequest)
	}
	if evictionLimitForm.MatchString(d.MemoryRequest) {
		copy.MemoryRequest = d.MemoryRequest
		requests = append(requests, "memory "+d.MemoryRequest)
	}
	if len(requests) > 0 {
		detail += "\nPod requested " + strings.Join(requests, ", ") + "."
	} else {
		detail += "\nPod resource requests unavailable."
	}
	detail, copy = nativeConstraintDetail(detail, copy, d.Constraints)
	return detail + "\nLower the CPU request in YAML to typical use if appropriate.", copy
}
