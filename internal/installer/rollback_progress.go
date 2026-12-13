package installer

import (
	"context"
	"errors"
	"fmt"
)

type rollbackProgressKey struct{}
type rollbackProgress struct {
	step, object string
	changing     bool
}

func rollbackStep(ctx context.Context, step, object string, changing bool) {
	if progress, ok := ctx.Value(rollbackProgressKey{}).(*rollbackProgress); ok {
		progress.step, progress.object = step, object
		progress.changing = progress.changing || changing
	}
}

func rollbackStopped(step, object string, changing bool, cause error) error {
	changes := "none; rollback writes have not started."
	if changing {
		changes = "rollback writes may have been applied; check the reported step before retrying."
	}
	detail := fmt.Sprintf("Step: %s\nObject: %s\nCause: %s\nChanges: %s", step, object, upgradeCause(cause), changes)
	var existing *Problem
	if errors.As(cause, &existing) {
		copy := *existing
		copy.Detail = detail
		if existing.Detail != "" {
			copy.Detail += "\n" + existing.Detail
		}
		return &copy
	}
	return described("rollback-stopped", cause, detail)
}

func rollbackPipeline(r Record) string {
	if pipeline := settingText(r.Source.Values, "pipeline", "namespace"); pipeline != "" {
		return pipeline
	}
	return pipelineNamespace(r.Namespace)
}
