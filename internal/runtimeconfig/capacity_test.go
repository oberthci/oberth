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

func TestCapacityPreservesIdentityCapacityAndFleetRoom(t *testing.T) {
	for _, tc := range []struct{ n, connections, tasks int }{{1, 65, 68}, {4, 68, 80}, {30, 94, 184}, {100, 164, 464}} {
		c, err := ResolveCapacity(&Capacity{ConcurrentRuns: tc.n})
		if err != nil {
			t.Fatal(err)
		}
		if c.GlobalConnections() != tc.connections || c.GlobalObservations() != tc.tasks {
			t.Fatal("fleet ceilings differ", tc, c)
		}
		if ConnectionsPerIdentity != 64 || ObservationsPerIdentity != 64 {
			t.Fatal("single-identity capacity regressed")
		}
		if c.GlobalConnections()-ConnectionsPerIdentity < tc.n || c.GlobalObservations()-ObservationsPerIdentity < 4*tc.n {
			t.Fatal("one identity can consume the fleet's room", tc)
		}
	}
}
