package testwait

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

// NamespaceUnavailable handles a failed private-namespace launch. Ordinary CI
// reports missing proof for a known kernel refusal; required qualification fails.
func NamespaceUnavailable(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.ENOSYS) {
		t.Fatalf("namespace launch failed: %v", err)
	}
	if os.Getenv("OBERTH_REQUIRE_HOLD_NAMESPACES") == "1" {
		t.Fatalf("required namespace test cannot run: %v", err)
	}
	t.Skipf("isolation proof: MISSING: private namespaces unavailable: %v", err)
}
