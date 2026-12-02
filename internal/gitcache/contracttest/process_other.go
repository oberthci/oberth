//go:build !linux

package contracttest

import "testing"

// NativeProcess requires Linux child subreapers, parent-death signals and /proc hook identity.
func NativeProcess(t testing.TB) {
	t.Helper()
	t.Skip("native Git cache requires Linux child subreapers, parent-death signals and /proc hook identity")
}
