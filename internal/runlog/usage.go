package runlog

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
)

func addBytes(to *logcontract.StorageBytes, value logcontract.StorageBytes) {
	to.Logical += value.Logical
	to.Allocated += value.Allocated
}

// Inventory pages directory work in batches of 128 and never takes the append
// gate. It follows no links, reads no output, and holds no database transaction.
func (s *Store) Inventory(ctx context.Context, clock func() time.Time) (logcontract.StoragePreview, error) {
	return s.InventoryProtection(ctx, clock, nil)
}

// InventoryProtection overlays current durable protection without granting
// deletion eligibility. Lookups run outside the append gate and file operations.
func (s *Store) InventoryProtection(ctx context.Context, clock func() time.Time, protected func(context.Context, string) (bool, error)) (logcontract.StoragePreview, error) {
	return s.inventoryProtection(ctx, clock, protected, nil)
}

func (s *Store) inventoryProtection(ctx context.Context, clock func() time.Time, protected func(context.Context, string) (bool, error), pending *[]string) (logcontract.StoragePreview, error) {
	budget := s.retentionBytes
	if budget == 0 {
		budget = logcontract.DefaultRetentionBudgetBytes
	}
	out := logcontract.StoragePreview{StartedAt: clock(), Complete: true, BudgetBytes: budget, TrimsRefused: s.trimRefusals.Load()}
	dir, err := s.root.Open(".")
	if err != nil {
		return out, storage(cannotListLogRootReason, err)
	}
	defer func() { _ = dir.Close() }()
	info, err := dir.Stat()
	if err != nil {
		return out, storage(cannotInspectLogEvidenceReason, err)
	}
	out.Directory, out.Complete = logcontract.FileStorage(info)
	var stat syscall.Statfs_t
	if err := syscall.Fstatfs(int(dir.Fd()), &stat); err != nil {
		return out, storage(cannotInspectLogEvidenceReason, err)
	}
	out.FreeBytes, out.FreeInodes = stat.Bavail*uint64(stat.Bsize), stat.Ffree
	if err := s.inventoryDirectory(ctx, dir, protectionSample{out: &out, lookup: protected, pending: pending}); err != nil {
		return out, err
	}
	s.spoolUsage(&out)
	s.readerUsage(&out)
	s.active.Range(func(_, _ any) bool { out.ActiveReservations++; return true })
	for _, size := range []logcontract.StorageBytes{out.Body, out.Index, out.Staging, out.Unknown, out.Directory, out.OpenSpools, out.OpenReaders} {
		out.LogicalBytes += size.Logical
		out.AllocatedBytes += size.Allocated
	}
	out.RetainedBytes = out.Body.Logical + out.Index.Logical
	out.FinishedAt = clock()
	if out.Complete {
		out.BudgetHeadroomBytes = new(max(int64(0), out.BudgetBytes-max(out.LogicalBytes, out.AllocatedBytes)))
	}
	return out, nil
}

func (s *Store) inventoryDirectory(ctx context.Context, dir *os.File, sample protectionSample) error {
	for {
		if err := ctx.Err(); err != nil {
			return storage(logOperationCanceledReason, err)
		}
		entries, readErr := dir.ReadDir(128)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return storage(logOperationCanceledReason, err)
			}
			id, size := s.inventoryEntry(ctx, entry.Name(), sample)
			if id != "" {
				if err := classifyUsage(ctx, id, size, sample); err != nil {
					return err
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return storage(cannotListLogEvidenceReason, readErr)
		}
	}
	return nil
}

func (s *Store) inventoryEntry(ctx context.Context, name string, sample protectionSample) (string, logcontract.StorageBytes) {
	out := sample.out
	info, err := s.root.Lstat(name)
	if err != nil {
		out.Complete = false
		out.UnknownEntries++
		return "", logcontract.StorageBytes{}
	}
	size, known := logcontract.FileStorage(info)
	out.Complete = out.Complete && known
	if !info.Mode().IsRegular() {
		out.NonregularEntries++
		out.UnknownEntries++
		out.Complete = false
		addBytes(&out.Unknown, size)
		return "", logcontract.StorageBytes{}
	}
	switch {
	case strings.HasSuffix(name, ".trimmed") && validID(strings.TrimSuffix(name, ".trimmed")) && info.Size() == 0:
		s.inventoryTrim(ctx, name, sample)
	case ownedRun(name) != "" && strings.HasSuffix(name, ".log"):
		addBytes(&out.Body, size)
	case ownedRun(name) != "":
		addBytes(&out.Index, size)
	case strings.HasPrefix(name, ".index-") || strings.HasPrefix(name, ".capture-"):
		addBytes(&out.Staging, size)
	default:
		out.UnknownEntries++
		out.Complete = false
		addBytes(&out.Unknown, size)
	}
	return ownedRun(name), size
}

type protectionSample struct {
	pending *[]string
	out     *logcontract.StoragePreview
	lookup  func(context.Context, string) (bool, error)
}

func classifyUsage(ctx context.Context, id string, size logcontract.StorageBytes, sample protectionSample) error {
	protected := false
	if sample.lookup != nil {
		var err error
		protected, err = sample.lookup(ctx, id)
		if err != nil {
			return err
		}
	}
	to := &sample.out.Unclassified
	if protected {
		to = &sample.out.Protected
	}
	addBytes(to, size)
	return nil
}

// Usage reads an immutable index outside the gate; byte counts are advisory
// observations. Capture truncation is separate from Meta's selected window.
func (s *Store) Usage(ctx context.Context, id string, now time.Time) (logcontract.Usage, error) {
	out := logcontract.Usage{PhysicalRunID: id, SampledAt: now, CaptureLimitBytes: s.limit, AccountingComplete: true, ProtectionReason: "archive eligibility unknown"}
	if err := checkID(id); err != nil {
		return out, err
	}
	if err := ctx.Err(); err != nil {
		return out, storage(logOperationCanceledReason, err)
	}
	s.usageFiles(id, &out)
	saved, err := s.load(id)
	if err != nil {
		out.AccountingComplete = false
		out.Incomplete = true
		return out, nil
	}
	out.Trimmed, err = s.trimmed(id)
	if err != nil {
		return out, err
	}
	out.CaptureLimited = saved.Reason == limitReason
	out.Incomplete = out.Trimmed || saved.Size != out.Body.Logical
	for _, entry := range saved.Containers {
		out.CaptureLimited = out.CaptureLimited || entry.Reason == limitReason
		out.Incomplete = out.Incomplete || entry.State != Captured || entry.Reason != ""
	}
	if out.CaptureLimited {
		out.CaptureReason = limitReason
		out.Incomplete = true
	}
	return out, nil
}

func (s *Store) usageFiles(id string, out *logcontract.Usage) {
	for _, file := range []struct {
		name string
		size *logcontract.StorageBytes
	}{{id + ".log", &out.Body}, {id + ".index.json", &out.Index}} {
		info, err := s.root.Lstat(file.name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			out.AccountingComplete = false
			continue
		}
		var known bool
		*file.size, known = logcontract.FileStorage(info)
		out.AccountingComplete = out.AccountingComplete && known
	}
}

func (s *Store) inventoryTrim(ctx context.Context, name string, sample protectionSample) {
	out := sample.out
	out.Evictions++
	id := strings.TrimSuffix(name, ".trimmed")
	body, err := s.archiveFile(id + ".log")
	if err != nil {
		out.Complete = false
		return
	}
	if !body.Present || body.Logical == 0 {
		return
	}
	if s.owner != nil {
		state, err := s.owner.ArchiveState(ctx, id)
		if err != nil {
			out.Complete = false
		} else if state.Receipt != "" || state.CompletionUnknown {
			return
		}
	}
	out.PendingTrims++
	if sample.pending != nil {
		*sample.pending = append(*sample.pending, id)
	}
}
