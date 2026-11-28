package runlog

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestLogUsageBudgetProtectedAndUnknown(t *testing.T) {
	s := newStore(t, 4096)
	if err := s.Append(t.Context(), "protected", []byte("protected output")); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(t.Context(), "unknown", []byte("unknown output")); err != nil {
		t.Fatal(err)
	}
	lookup := func(_ context.Context, id string) (bool, error) { return id == "protected", nil }
	out, err := s.InventoryProtection(t.Context(), usageClock, lookup)
	if err != nil || !out.Complete || out.Protected.Logical == 0 || out.Unclassified.Logical == 0 || out.ReclaimableBytes != nil {
		t.Fatal(out, err)
	}
	checkProtectionTotals(t, out)
	checkProtectedOnlyUsage(t, s)
	failure := errors.New("protection unavailable")
	_, err = s.InventoryProtection(t.Context(), usageClock, func(context.Context, string) (bool, error) { return false, failure })
	if !errors.Is(err, failure) {
		t.Fatal("protection failure hidden", err)
	}
}

func checkProtectedOnlyUsage(t *testing.T, s *Store) {
	t.Helper()
	only, err := s.InventoryProtection(t.Context(), usageClock, func(context.Context, string) (bool, error) { return true, nil })
	if err != nil || only.Unclassified != (logcontract.StorageBytes{}) || only.ReclaimableBytes != nil || only.Protected.Logical != only.Body.Logical+only.Index.Logical {
		t.Fatal("protected-only preview promised reclamation", only, err)
	}
}

func checkProtectionTotals(t *testing.T, out logcontract.StoragePreview) {
	t.Helper()
	if out.Protected.Logical+out.Unclassified.Logical != out.Body.Logical+out.Index.Logical || out.Protected.Allocated+out.Unclassified.Allocated != out.Body.Allocated+out.Index.Allocated {
		t.Fatal("physical archives misclassified or duplicated", out)
	}
}

func TestLogUsageProtectionLookupWriterIsolation(t *testing.T) {
	s := newStore(t, 4096)
	if err := s.Append(t.Context(), "selected", []byte("output")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	blocked, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var once sync.Once
	go func() {
		_, err := s.InventoryProtection(ctx, usageClock, func(ctx context.Context, _ string) (bool, error) {
			once.Do(func() { close(blocked) })
			select {
			case <-release:
				return true, nil
			case <-ctx.Done():
				return false, ctx.Err()
			}
		})
		done <- err
	}()
	select {
	case <-blocked:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	err := s.Append(ctx, "other", []byte("unrelated output"))
	close(release)
	if err != nil {
		t.Fatal("append waited for protection lookup", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
