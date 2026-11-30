//go:build observe_cost && darwin

package argojob_test

import (
	"os"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

func costProcessUsage(t *testing.T) (int64, float64) {
	t.Helper()
	var usage syscall.Rusage
	compositionOK(t, syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	cpu := float64(usage.Utime.Sec+usage.Stime.Sec)*1000 + float64(usage.Utime.Usec+usage.Stime.Usec)/1000
	// rusage_info_v2 is the host SDK's stable UUID plus eighteen uint64 fields.
	// PROC_INFO_CALL_PIDRUSAGE=9 and RUSAGE_INFO_V2=2 read only this process.
	var info struct {
		UUID   [16]byte
		Values [18]uint64
	}
	_, _, err := syscall.RawSyscall6(syscall.SYS_PROC_INFO, 9, uintptr(os.Getpid()), 2, 0, uintptr(unsafe.Pointer(&info)), 0)
	runtime.KeepAlive(&info)
	if err != 0 {
		t.Fatal("process write counter unavailable", err)
	}
	return int64(info.Values[17]), cpu
}

func TestObserveCostProcessCounters(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "counter-")
	compositionOK(t, err)
	defer func() { compositionOK(t, file.Close()) }()
	before, cpuBefore := costProcessUsage(t)
	const size = 1 << 20
	_, err = file.Write(make([]byte, size))
	compositionOK(t, err)
	compositionOK(t, file.Sync())
	after, cpuAfter := costProcessUsage(t)
	if after-before < size || cpuAfter < cpuBefore {
		t.Fatal("process counter did not account for synced fixture", before, after, cpuBefore, cpuAfter)
	}
}
