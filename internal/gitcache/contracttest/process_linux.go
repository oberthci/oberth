//go:build linux

package contracttest

import "testing"

// NativeProcess requires the kernel ownership boundary used by the real Git cache.
func NativeProcess(testing.TB) {}
