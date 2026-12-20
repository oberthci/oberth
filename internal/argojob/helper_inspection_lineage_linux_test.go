package argojob

import (
	"errors"
	"slices"
	"syscall"
	"testing"
)

func TestInspectionRereadsAfterParentDisappears(t *testing.T) {
	for _, tc := range []struct {
		name      string
		refreshed holdProcStat
		readErr   error
		want      bool
		wantErr   error
	}{
		{name: "reparented", refreshed: holdProcStat{parent: 40, start: 5}, want: true},
		{name: "already gone", readErr: syscall.ESRCH},
		{name: "cannot read", readErr: syscall.EACCES, wantErr: syscall.EACCES},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := holdProcessSweep{protected: map[int]bool{40: true}, prior: map[int]uint64{40: 1}}
			var reads []int
			record, target, err := s.inspectionTarget(t.Context(), 42, holdProcStat{parent: 41, start: 5}, func(pid int) (holdProcStat, error) {
				reads = append(reads, pid)
				if pid == 41 {
					return holdProcStat{}, syscall.ENOENT
				}
				return tc.refreshed, tc.readErr
			})
			if record != tc.refreshed || target != tc.want || !errors.Is(err, tc.wantErr) || !slices.Equal(reads, []int{41, 42}) {
				t.Fatal("incorrect ancestry decision", target, err, reads)
			}
		})
	}
}
