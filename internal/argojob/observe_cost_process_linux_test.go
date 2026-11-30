//go:build observe_cost && linux

package argojob_test

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func costProcessUsage(t *testing.T) (int64, float64) {
	t.Helper()
	var usage syscall.Rusage
	compositionOK(t, syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	cpu := float64(usage.Utime.Sec+usage.Stime.Sec)*1000 + float64(usage.Utime.Usec+usage.Stime.Usec)/1000
	body, err := os.ReadFile("/proc/self/io")
	compositionOK(t, err)
	for _, line := range strings.Split(string(body), "\n") {
		if value, ok := strings.CutPrefix(line, "write_bytes: "); ok {
			count, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			compositionOK(t, err)
			return count, cpu
		}
	}
	t.Fatal("process write byte counter missing")
	return 0, cpu
}
