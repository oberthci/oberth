package argoworkflow

import (
	"strings"

	"github.com/oberthci/oberth/internal/nativebinding"
)

// Released server-owned metadata still gets the existing ownership refusal.
func reservedMetadataCode(key string) string {
	if !strings.HasPrefix(key, "oberth.ci/") {
		return "reserved"
	}
	switch key {
	case SecretPathsAnnotation, nativebinding.RunLabel, nativebinding.EngineLabel,
		nativebinding.RepositoryLabel, nativebinding.CommitLabel, nativebinding.TriggerLabel,
		nativebinding.TierLabel, nativebinding.RunIDAnnotation, nativebinding.RefAnnotation,
		nativebinding.IdentityAnnotation, nativebinding.AdmissionAnnotation, nativebinding.RecordFinalizer:
		return "reserved"
	}
	return "feature"
}
