package argojob

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func protectHoldClient() error {
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return fmt.Errorf("hold client protection unavailable")
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return err
	}
	for line := range strings.SplitSeq(string(status), "\n") {
		if value, ok := strings.CutPrefix(line, "TracerPid:"); ok && strings.TrimSpace(value) == "0" {
			return nil
		}
	}
	return fmt.Errorf("hold client is traced")
}
