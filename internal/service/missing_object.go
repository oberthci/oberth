package service

import (
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A named missing-object reason needs the typed reference from this run. Opaque
// strings, including event summaries, still go through the fixed catalogue.
func diagnosticReason(reason string, diagnostic *stepmodel.NativeDiagnostic) string {
	if missing, _, ok := stepmodel.MissingObject(diagnostic); ok && missing == reason {
		return missing
	}
	if named, _, ok := stepmodel.NativeRefusal(diagnostic); ok && named == reason {
		return named
	}
	return safeNativeReason(reason)
}

func nativeResourceDetail(diagnostic *stepmodel.NativeDiagnostic) (string, *stepmodel.NativeDiagnostic, bool) {
	if _, detail, ok := stepmodel.MissingObject(diagnostic); ok {
		return detail, &stepmodel.NativeDiagnostic{Source: diagnostic.Source, Cause: diagnostic.Cause, ResourceName: diagnostic.ResourceName}, true
	}
	if _, detail, ok := stepmodel.NativeRefusal(diagnostic); ok {
		return detail, &stepmodel.NativeDiagnostic{Source: diagnostic.Source, Cause: diagnostic.Cause, ResourceName: diagnostic.ResourceName, Owner: diagnostic.Owner}, true
	}
	return evictionDetail(diagnostic)
}
