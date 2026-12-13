package assistpatch

import "testing"

// One run sealing (one work reservation) while another run's first fresh delivery
// caches a tiny policy: is the capacity refusal cached for the other run's life?
func TestProbeHeadroomCachesTransientCapacity(t *testing.T) {
	m := NewMemory()
	if err := m.With(t.Context(), "sealing", func(*State, bool) error {
		return m.Delivery(t.Context(), "other", func(s *State, _ bool) error {
			if !s.PolicyChecked {
				s.PolicyChecked = true
				s.Ignores = map[string][]byte{".gitignore": []byte("cache/\n")}
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	t.Logf("during sealing: used=%d err=%v", m.used, m.runs["other"].state.PolicyErr)
	var after State
	_ = m.Delivery(t.Context(), "other", func(s *State, _ bool) error { after = *s; return nil })
	t.Logf("after sealing finished: checked=%v err=%v ignores=%d", after.PolicyChecked, after.PolicyErr, len(after.Ignores))
	if after.PolicyErr != nil {
		t.Error("REGRESSION: transient pressure from another run's patch work disabled capture for this run's lifetime")
	}
}
