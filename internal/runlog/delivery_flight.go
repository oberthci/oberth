package runlog

import (
	"context"
	"errors"
	"math"
	"sync"
)

type deliveryFlight struct {
	active, closed int64
	sources        map[string]bool
}

func (s *Store) deliveryKnown(id string, saved index) bool {
	f := s.deliveries[id]
	if saved.PendingDeliveries == 0 && (f == nil || f.active == 0) {
		return true
	}
	return saved.PendingDeliveries == pendingCallbacks(f, saved)
}

// BeginDelivery durably records anonymous secret/Pod callback acceptance.
// Closing joins the callback; only synced reconciliation clears the durable
// count. A restart loses the matching process count and must refuse handoff.
func (s *Store) BeginDelivery(ctx context.Context, id string) (func(), error) {
	return s.beginDelivery(ctx, id, nil)
}

func (s *Store) beginDelivery(ctx context.Context, id string, source *pendingSource) (func(), error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	if err := s.lockWrite(ctx, id); err != nil {
		return nil, err
	}
	defer s.unlock()
	if s.deliveries[id] == nil && len(s.deliveries) >= maxArchiveAdmissions {
		return nil, archiveSealed()
	}
	saved, err := s.load(id)
	if err != nil {
		return nil, err
	}
	if source != nil && (len(saved.PendingSources) >= maxVolatileDeliveryReceipts || s.deliveries[id] != nil && len(s.deliveries[id].sources) >= maxVolatileDeliveryReceipts) {
		return nil, archiveSealed()
	}
	if saved.PendingDeliveries == math.MaxInt64 {
		return nil, storage(deliveryEvidenceUnavailableReason, nil)
	}
	reconciled, err := s.deliveryReconciled(id, &saved)
	if err != nil {
		return nil, err
	}
	saved.PendingDeliveries++
	if source != nil {
		saved.PendingSources = append(saved.PendingSources, *source)
	}
	if err := s.save(id, saved); err != nil {
		return s.beginUncertainDelivery(ctx, id, err)
	}
	done := s.deliveryJoined(ctx, id, reconciled)
	if source != nil {
		f := s.deliveries[id]
		if f.sources == nil {
			f.sources = map[string]bool{}
		}
		f.sources[source.Token] = true
	}
	return done, nil
}

// A visible zero can be the previous reconciliation rename whose sync reply
// failed. Reconcile that batch before durably accepting the next callback.
func (s *Store) deliveryReconciled(id string, saved *index) (bool, error) {
	f := s.deliveries[id]
	if f == nil || f.active != 0 || f.closed == 0 || saved.PendingDeliveries != 0 {
		return false, nil
	}
	return true, s.reconcileDelivery(id, saved)
}

func (s *Store) deliveryJoined(ctx context.Context, id string, reconciled bool) func() {
	f := s.deliveries[id]
	if f == nil {
		f = &deliveryFlight{}
		s.deliveries[id] = f
	}
	if reconciled {
		f.closed = 0
		f.sources = nil
		s.infrastructureHealth.purge(id)
	}
	f.active++
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = s.lock(context.WithoutCancel(ctx))
			defer s.unlock()
			f.active--
			f.closed++
			s.finishDelivery(id, f)
		})
	}
}

// A receipt-volume failure must not alter the delivery result. Bound stores
// retain uncertainty in SQL before work; standalone stores retain local drain.
// The active callback prevents a seal while SQL is acquired outside the gate.
func (s *Store) beginUncertainDelivery(ctx context.Context, id string, writeErr error) (func(), error) {
	done := s.deliveryJoined(ctx, id, false)
	if s.owner == nil {
		return done, nil
	}
	s.unlock()
	err := s.owner.MarkArchiveUnknown(ctx, id)
	_ = s.lock(context.WithoutCancel(ctx))
	if err != nil {
		s.deliveries[id].active--
		s.deliveries[id].closed++
		return nil, errors.Join(writeErr, err)
	}
	return done, nil
}

func (s *Store) finishDelivery(id string, f *deliveryFlight) {
	if f.active != 0 {
		return
	}
	saved, err := s.load(id)
	if err != nil || s.reconcileDelivery(id, &saved) != nil {
		return
	}
	if s.save(id, saved) == nil {
		f.closed = 0
		s.infrastructureHealth.purge(id)
		delete(s.deliveries, id)
	}
}

func (s *Store) reconcileDelivery(id string, saved *index) error {
	var closed int64
	if f := s.deliveries[id]; f != nil {
		if f.active != 0 {
			return archiveSealed()
		}
		closed = pendingCallbacks(f, *saved)
	}
	if saved.PendingDeliveries != closed && saved.PendingDeliveries != 0 {
		return storage(deliveryEvidenceUnavailableReason, nil)
	}
	merged, err := s.infrastructureHealth.full(id, saved.Infrastructure)
	if err != nil {
		return err
	}
	saved.Infrastructure, saved.PendingDeliveries = merged, 0
	saved.PendingSources = nil
	return nil
}
