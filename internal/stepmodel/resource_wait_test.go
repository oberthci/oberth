package stepmodel_test

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
	"time"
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
	for _, reason := range []string{"Timed out waiting for CPU", "Timed out waiting for memory", "Timed out waiting for a node"} {
		if !stepmodel.ResourceDeadline(reason) || stepmodel.NativeWait(reason) || len(reason) > 40 {
			t.Fatal("deadline treated as current wait", reason)
		}
		if stepmodel.ResourceDeadline(reason + "\nprivate") {
			t.Fatal("unbounded deadline reason accepted")
		}
	}
	d := &stepmodel.NativeDiagnostic{Cause: "node_deadline", Source: "pod", ResourceWait: &stepmodel.ResourceWaitFact{Since: time.Unix(100, 0), Resource: "cpu", Request: 3020}}
	copy := d.Clone()
	copy.ResourceWait.Request = 1
	if d.ResourceWait.Request != 3020 || !copy.ResourceWait.Since.Equal(d.ResourceWait.Since) {
		t.Fatal("clone aliased or erased deadline facts", d, copy)
	}
}
