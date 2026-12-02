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
