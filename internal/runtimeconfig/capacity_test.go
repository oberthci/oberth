package runtimeconfig

import "testing"

func TestCapacityUsesOneBoundedInput(t *testing.T) {
	c, err := ResolveCapacity(nil)
	if err != nil || c.ConcurrentRuns != 4 {
		t.Fatal("default capacity", c, err)
	}
	for _, n := range []int{-1, 0, 1, 30, 100, 101} {
		input := Capacity{ConcurrentRuns: n}
		c, err := ResolveCapacity(&input)
		if n >= 1 && n <= 100 {
			if err != nil || c.ConcurrentRuns != n {
				t.Fatal(n, c, err)
			}
		} else if err == nil {
			t.Fatal("invalid capacity accepted", n)
		}
	}
}

func TestCapacityPreservesSharedPoolAndIdentityFloor(t *testing.T) {
	for _, n := range []int{1, 4, 30, 100} {
		c, err := ResolveCapacity(&Capacity{ConcurrentRuns: n})
		if err != nil {
			t.Fatal(err)
		}
		if c.GlobalConnections() != 256 {
			t.Fatal("shared pool regressed below existing streams", n, c.GlobalConnections())
		}
		if ConnectionsPerIdentity != 64 || ConnectionFloorPerIdentity != 4 || ObservationsPerIdentity != 64 || RetainedObservationsPerIdentity != 1024 {
			t.Fatal("identity allowances changed")
		}
	}
}
