package assistpatch

// TryLock takes the existing run-operation gate without a work reservation or
// waiting. The caller must release it after its checkpoint removal is synced.
func (m *Memory) TryLock(id string) (func(), bool) {
	s, err := m.acquire(id, 0)
	if err != nil {
		return nil, false
	}
	select {
	case s.gate <- struct{}{}:
		m.mu.Lock()
		current := m.runs[id] == s
		m.mu.Unlock()
		if !current {
			<-s.gate
			m.releaseSlot(id, s)
			return nil, false
		}
		return func() {
			<-s.gate
			m.releaseSlot(id, s)
		}, true
	default:
		m.releaseSlot(id, s)
		return nil, false
	}
}
