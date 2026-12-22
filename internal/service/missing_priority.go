package service

import "github.com/oberthci/oberth/internal/stepmodel"

func diagnosticReason(reason string, diagnostic *stepmodel.NativeDiagnostic) string {
	if pinned, _ := stepmodel.VolumeWait(diagnostic); pinned != "" && pinned == reason {
		return pinned
	}
	if missing, _, ok := stepmodel.MissingPriority(diagnostic); ok && missing == reason {
		return missing
	}
	return safeNativeReason(reason)
}

func nativeResourceDetail(diagnostic *stepmodel.NativeDiagnostic) (string, *stepmodel.NativeDiagnostic, bool) {
	if _, detail, ok := stepmodel.MissingPriority(diagnostic); ok {
		return detail, &stepmodel.NativeDiagnostic{Source: diagnostic.Source, Cause: diagnostic.Cause, ResourceName: diagnostic.ResourceName}, true
	}
	return evictionDetail(diagnostic)
}
