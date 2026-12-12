//go:build !linux

package argojob

import (
	"fmt"
	"github.com/oberthci/oberth/internal/testwait"
	"syscall"
	"testing"
)

func TestInspectionCannotInvokeRerunEvenWithoutSecrets(t *testing.T) {
	testwait.NamespaceUnavailable(t, fmt.Errorf("held-command reruns require Linux PID namespaces: %w", syscall.ENOSYS))
}
