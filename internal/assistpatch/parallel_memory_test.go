package assistpatch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestFiveParallelAssistReservations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewMemory()
		// Retain maximum-size source, export snapshots and patch for each held run.
		blob := make([]byte, MaxBytes)
		files := map[string]File{"large": {Data: blob[:MaxFile]}, "small": {Data: blob[MaxFile:]}}
		for i := range 5 {
			if err := m.Delivery(t.Context(), fmt.Sprint(i), func(s *State, _ bool) error {
				s.Patch = blob[:MaxPatchBytes]
				s.Overlay, s.Base = files, files
				s.ExportParts = map[string]ExportPart{"step": {Files: files}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		release := make(chan struct{})
		done := make(chan error, 5)
		entered := 0
		for i := range 5 {
			go func() {
				done <- m.With(t.Context(), fmt.Sprint(i), func(s *State, _ bool) error {
					entered++
					<-release
					return context.Canceled
				})
			}()
			synctest.Wait()
		}
		close(release)
		for range 5 {
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Error("parallel hold refused", err)
			}
		}
		for i := range 5 {
			m.Drop(fmt.Sprint(i))
		}
		if entered != 5 || m.used != 0 || len(m.runs) != 0 {
			t.Fatal("parallel capacity or cleanup", entered, m.used, len(m.runs))
		}
	})
}

func TestAssistCapacityRefusalGivesAction(t *testing.T) {
	p := publicerr.Classify(Refuse(CapacityReason))
	if len(p.Reason()) > 40 || !strings.Contains(p.Reason(), "retry") || len(p.Remedy()) > 120 || !strings.Contains(p.Remedy(), "resume") {
		t.Fatal("capacity refusal must give a bounded action and remedy", p)
	}
}
