package argojob

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTimeoutHoldOriginalProcessGroup(t *testing.T) {
	parent, err := syscall.Getpgid(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, budget := range []time.Duration{0, time.Minute} {
		t.Run(budget.String(), func(t *testing.T) {
			r, _ := portableTimeoutRuntime(t)
			r.commandTimeout = budget
			var output bytes.Buffer
			result, canceled, launched := r.runOriginal(t.Context(), []string{"sh", "-c", "ps -o pgid= -p $$"}, HoldIO{Out: &output, Err: io.Discard})
			if result.code != 0 || canceled || !launched {
				t.Fatal("group probe failed", result, canceled, launched)
			}
			group, err := strconv.Atoi(strings.TrimSpace(output.String()))
			if err != nil {
				t.Fatal(err)
			}
			if same := group == parent; same != (budget == 0) {
				t.Fatal("original command group changed outside deadline scope", budget, group, parent)
			}
		})
	}
}
