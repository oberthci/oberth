package installer

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/oberthci/oberth/internal/sourcedelivery"
	"helm.sh/helm/v3/pkg/chart"
)

func sourceDeliveryValues(ch *chart.Chart, values map[string]any, namespace string) (map[string]any, error) {
	if values["sourceDelivery"] != nil && ch.Values["sourceDelivery"] == nil {
		return nil, problem("source-delivery-chart", nil)
	}
	resolved, err := inputs(ch, values, namespace)
	if err != nil {
		return nil, err
	}
	if _, err = sourceDeliverySettings(resolved); err != nil {
		return nil, err
	}
	return resolved, nil
}

func sourceDeliverySettings(values map[string]any) (*sourcedelivery.Settings, error) {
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
	settings := &sourcedelivery.Settings{ConcurrentRuns: wire.ConcurrentRuns}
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
	if settings.ConcurrentRuns == sourcedelivery.DefaultConcurrentRuns && !changed {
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
