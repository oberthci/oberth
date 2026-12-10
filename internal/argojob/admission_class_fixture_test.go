package argojob_test

import (
	"context"
	"fmt"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

// The captured Colors spec and repository build use these installed classes.
// Other names stay absent, so the fixtures retain live class validation.
func installedFixtureClass(ctx context.Context, ref admissioncontract.ClusterReference) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ref.Kind == "PriorityClass" {
		switch ref.Name {
		case "oberth-run-oberth-lint", "oberth-run-oberth-qualification":
			return nil
		}
	}
	return fmt.Errorf("uninstalled fixture class: %s %s", ref.Kind, ref.Name)
}
