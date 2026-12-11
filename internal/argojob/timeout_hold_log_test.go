package argojob

import "testing"

func TestTimeoutHoldLogDoesNotAccumulate(t *testing.T) {
	const writes = 64
	p := make([]byte, 4096)
	allocations := testing.AllocsPerRun(1, func() {
		w := &timeoutHoldLog{lines: make(chan string, 1)}
		for range writes {
			if n, err := w.Write(p); n != len(p) || err != nil {
				t.Fatal("log write failed", n, err)
			}
			if got := <-w.lines; got != string(p) {
				t.Fatal("log observation changed")
			}
		}
	})
	// Each observation owns one string; the channel needs two allocations.
	// Additional growing buffers retain copies of already consumed observations.
	if allocations > writes+3 {
		t.Fatal("log allocates beyond consumed observations", allocations)
	}
}
