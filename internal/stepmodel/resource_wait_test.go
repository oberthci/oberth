package stepmodel_test

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
)

func TestResourceWaitAcceptsOnlyWholeBoundedReasons(t *testing.T) {
	for _, reason := range []string{"not enough CPU on any node", "not enough memory on any node"} {
		if !stepmodel.ResourceWait(reason) || !stepmodel.NativeWait(reason) {
			t.Fatal(reason)
		}
	}
	for _, reason := range []string{"needs 3.0 CPU; 1.2 free", "needs 4 GiB memory; 2 GiB free", "needs secret CPU; 1.2 free", "needs .2 CPU; 1.2 free", "needs 2. CPU; 1.2 free", "needs 2..1 CPU; 1.2 free", "needs 2 CPU; -1 free", "needs 2 CPU; 1 free\nprivate", "needs " + strings.Repeat("1", 40) + " CPU; 1 free"} {
		if stepmodel.ResourceWait(reason) {
			t.Fatal("unsafe reason", reason)
		}
	}
}

func TestResourceDeadlineIsBoundedAndTerminal(t *testing.T) {
	for _, reason := range []string{"Timed out waiting for CPU", "Timed out waiting for memory", "Timed out waiting for node"} {
		if !stepmodel.ResourceDeadline(reason) || stepmodel.NativeWait(reason) || len(reason) > 40 {
			t.Fatal("deadline treated as current wait", reason)
		}
		if stepmodel.ResourceDeadline(reason + "\nprivate") {
			t.Fatal("unbounded deadline reason accepted")
		}
	}
	d := &stepmodel.NativeDiagnostic{Cause: "node_deadline", Source: "pod", WaitSeconds: new(int64(600)), CPURequest: "3020m", MemoryRequest: "576Mi"}
	copy := d.Clone()
	*copy.WaitSeconds = 1
	if *d.WaitSeconds != 600 || copy.CPURequest != d.CPURequest || copy.MemoryRequest != d.MemoryRequest {
		t.Fatal("clone aliased or erased deadline facts", d, copy)
	}
}
