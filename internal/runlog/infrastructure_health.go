package runlog

import (
	"slices"
	"sync"
)

// Missed writes retain only the latest exact delivery result in memory. A lost
// success masks stale failures; a lost failure is uncertain, never infrastructure.
// When a run's lost results exceed a bound, only that run becomes uncertain;
// other runs keep their own evidence. This fallback is independent of the
// volume. Overflow refuses handoff without forgetting uncertainty. Production
// delivery registration leaves a durable count that also fences restart.
type deliveryEvidenceHealth struct {
	mu        sync.Mutex
	runs      map[string][]InfrastructureReceipt
	count     int
	uncertain []string // oldest first; cleared by purge
	overflow  bool     // Never forget uncertainty when even the run bound is full.
}

const (
	maxVolatileDeliveryReceipts = 1024
	maxVolatileRunReceipts      = 64
	maxUncertainDeliveryRuns    = 4096
)

func laterDelivery(old, next InfrastructureReceipt) bool {
	return old.FinishedAt.After(next.FinishedAt) || old.FinishedAt.Equal(next.FinishedAt) && old.Delivered && !next.Delivered
}

// remember retains every missed delivery, including success without an older
// failure. The complete archive snapshot promises those successful timings.
func (h *deliveryEvidenceHealth) remember(r InfrastructureReceipt, writeErr error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if slices.Contains(h.uncertain, r.RunID) {
		return
	}
	if h.runs == nil {
		h.runs = map[string][]InfrastructureReceipt{}
	}
	events := h.runs[r.RunID]
	i := slices.IndexFunc(events, r.sameDelivery)
	if i >= 0 && laterDelivery(events[i], r) {
		return
	}
	if writeErr == nil {
		if i >= 0 {
			h.drop(r.RunID, i)
		}
		return
	}
	r.Uncertain = !r.Delivered
	if i >= 0 {
		events[i] = r
		return
	}
	if len(events) >= maxVolatileRunReceipts || h.count >= maxVolatileDeliveryReceipts {
		h.markUncertain(r.RunID)
		return
	}
	h.runs[r.RunID] = append(events, r)
	h.count++
}

func (h *deliveryEvidenceHealth) drop(id string, i int) {
	h.runs[id] = slices.Delete(h.runs[id], i, i+1)
	h.count--
	if len(h.runs[id]) == 0 {
		delete(h.runs, id)
	}
}

func (h *deliveryEvidenceHealth) markUncertain(id string) {
	h.count -= len(h.runs[id])
	delete(h.runs, id)
	if len(h.uncertain) >= maxUncertainDeliveryRuns {
		h.overflow = true
		return
	}
	h.uncertain = append(h.uncertain, id)
}

func (h *deliveryEvidenceHealth) merge(id string, durable []InfrastructureReceipt) ([]InfrastructureReceipt, error) {
	merged, err := h.full(id, durable)
	return slices.DeleteFunc(merged, func(r InfrastructureReceipt) bool { return r.Delivered }), err
}

func (h *deliveryEvidenceHealth) full(id string, durable []InfrastructureReceipt) ([]InfrastructureReceipt, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.overflow || slices.Contains(h.uncertain, id) {
		return nil, storage(deliveryEvidenceUnavailableReason, nil)
	}
	merged := slices.Clone(durable)
	for _, r := range h.runs[id] {
		i := slices.IndexFunc(merged, r.sameDelivery)
		if i < 0 {
			merged = append(merged, r)
		} else if !laterDelivery(merged[i], r) {
			merged[i] = r
		}
	}
	return merged, nil
}

func (h *deliveryEvidenceHealth) purge(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.count -= len(h.runs[id])
	delete(h.runs, id)
	h.uncertain = slices.DeleteFunc(h.uncertain, func(u string) bool { return u == id })
}
