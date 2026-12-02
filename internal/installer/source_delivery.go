package installer

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"helm.sh/helm/v3/pkg/chart"
	"k8s.io/apimachinery/pkg/api/resource"
)

func sourceDeliveryValues(ch *chart.Chart, values map[string]any, namespace string) (map[string]any, error) {
	selected, err := sourceDeliverySettings(values)
	if err != nil {
		return nil, err
	}
	supported := ch.Values["sourceDelivery"] != nil
	if !supported {
		if selected != nil && selected.ConcurrentRuns != runtimeconfig.DefaultConcurrentRuns {
			return nil, problem("source-delivery-chart", nil)
		}
		values = copyValues(values)
		delete(values, "sourceDelivery")
	}
	resolved, err := inputs(ch, values, namespace)
	if err != nil {
		return nil, err
	}
	settings, err := sourceDeliverySettings(resolved)
	if err != nil {
		return nil, err
	}
	if settings != nil {
		if err = sourceDeliveryStorage(resolved, settings); err != nil {
			return nil, err
		}
	}
	// Save only a selected size; chart defaults must not become operator choices.
	if selected == nil || !supported {
		delete(resolved, "sourceDelivery")
	}
	// Sizing is derived at rendering; persist the operator's ceiling, so a later
	// snapshot can raise the effective cap without losing the reviewed choice.
	if runs, ok := resolved["runs"].(map[string]any); ok {
		original, _ := merge(ch.Values, values)["runs"].(map[string]any)
		runs["parallel"] = original["parallel"]
	}
	return resolved, nil
}

func sourceDeliveryStorage(values map[string]any, settings *runtimeconfig.Capacity) error {
	storage, _ := values["storage"].(map[string]any)
	size, _ := storage["size"].(string)
	capacity, err := resource.ParseQuantity(size)
	b, _ := sourcedelivery.ResolveSettings(settings)
	required := resource.NewQuantity(2*int64(b.Archives)*sourcedelivery.MaxMainArchiveBytes, resource.BinarySI)
	logs, _ := values["logs"].(map[string]any)
	if budget, ok := logs["retention_budget_bytes"]; ok {
		raw, _ := json.Marshal(budget)
		var bytes int64
		if json.Unmarshal(raw, &bytes) != nil || bytes <= 0 {
			return problem("log-retention-budget", nil)
		}
		logs["retention_budget_bytes"] = bytes
		required = resource.NewQuantity(int64(b.Archives)*sourcedelivery.MaxMainArchiveBytes+logcontract.DatabaseReserveBytes+logcontract.WorkingReserveBytes, resource.BinarySI)
		required.Add(*resource.NewQuantity(bytes, resource.BinarySI))
	}
	if err != nil || capacity.Cmp(*required) < 0 {
		return problem("source-delivery-storage", err)
	}
	return nil
}

func sourceDeliverySettings(values map[string]any) (*runtimeconfig.Capacity, error) {
	value, present := values["sourceDelivery"]
	if !present {
		return nil, nil
	}
	raw, err := json.Marshal(value)
	var wire struct {
		ConcurrentRuns int `json:"concurrentRuns"`
	}
	if err != nil {
		return nil, problem("source-delivery", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&wire); err != nil {
		return nil, problem("source-delivery", err)
	}
	settings := &runtimeconfig.Capacity{ConcurrentRuns: wire.ConcurrentRuns}
	if _, err = sourcedelivery.ResolveSettings(settings); err != nil {
		return nil, problem("source-delivery", err)
	}
	return settings, nil
}

func reviewSourceDelivery(p *Plan, values map[string]any) []string {
	settings, _ := sourceDeliverySettings(values)
	if settings == nil {
		return nil
	}
	before, _ := sourceDeliverySettings(merge(p.release.chart.Values, p.history.Choices.Values))
	changed := p.history.Deployed.Number > 0 && before != nil && *before != *settings
	if settings.ConcurrentRuns == runtimeconfig.DefaultConcurrentRuns && !changed {
		return nil
	}
	b, _ := sourcedelivery.ResolveSettings(settings)
	runs := fmt.Sprint(settings.ConcurrentRuns)
	if changed {
		runs = fmt.Sprintf("%d -> %d", before.ConcurrentRuns, settings.ConcurrentRuns)
	}
	return []string{fmt.Sprintf("Source delivery: %s runs; build/archive/transfer/auth/wait=%d/%d/%d/%d/%d", runs, b.Exports, b.Archives, b.Transfers, b.Auth, b.WorkflowWaiters)}
}

func changedSourceDelivery(p *Plan) bool {
	before, _ := sourceDeliverySettings(merge(p.release.chart.Values, p.history.Choices.Values))
	after, _ := sourceDeliverySettings(p.request.Values)
	return before != nil && after != nil && *before != *after
}
