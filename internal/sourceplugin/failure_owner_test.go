package sourceplugin

import (
	"github.com/oberthci/oberth/internal/publicerr"
	"strings"
	"testing"
)

func TestSourcePluginDoesNotAdviseRerunForServerBug(t *testing.T) {
	err := responseStatus(500)
	e := publicerr.Classify(err)
	if e.Owner() != publicerr.OwnerInvariant || e.Retryable() || strings.Contains(err.Error(), "Retry the step") {
		t.Fatal("source server bug became transient step retry", e)
	}
}
