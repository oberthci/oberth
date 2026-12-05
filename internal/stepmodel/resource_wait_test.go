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
