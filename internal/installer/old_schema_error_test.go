package installer

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestOnlyTypedOldSchemaAdviceCrossesReviewBoundary(t *testing.T) {
	for _, err := range []error{errors.New("private/path: Backup schema 18 is too old."), publicerr.New(publicerr.SchemaRefused, "Database schema is newer.", "Use its release.", nil)} {
		if oldSchemaError(err) != nil {
			t.Fatal("ordinary error crossed the boundary")
		}
	}
	wrapped := fmt.Errorf("private/archive/path: %w", (&stateport.OldSchemaError{Schema: 18}).Refusal())
	old := oldSchemaError(wrapped)
	if old == nil || old.Schema != 18 || strings.Contains(old.Refusal().Error(), "private") {
		t.Fatal("typed refusal was lost or leaked wrapper details")
	}
	sentence := old.Refusal().Reason() + " " + old.Refusal().Remedy()
	if len(sentence) > 110 || len(old.Refusal().Error()) > 110 {
		t.Fatal("old-schema sentence exceeds its bound", len(sentence))
	}
}
