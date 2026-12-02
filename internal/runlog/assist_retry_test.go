package runlog

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestAssistRetryCompletesDurabilityAndFollowReceipt(t *testing.T) {
	for _, point := range []string{"index.after-rename", "index.before-directory-sync", "index.after-directory-sync"} {
		t.Run(point, func(t *testing.T) { checkAssistRetryDurability(t, point) })
	}
}

func checkAssistRetryDurability(t *testing.T, point string) {
	s := newStore(t, 4096)
	entry := native("held")
	checkpoint := func() error {
		return s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader("original error\n")), Sequence: 2, Banner: "resuming step\n"})
	}
	injected := errors.New("sync interrupted")
	attempts := 0
	s.archiveFault = func(at string) error {
		if at == point {
			attempts++
			return injected
		}
		return nil
	}
	for range 2 {
		if err := checkpoint(); !errors.Is(err, injected) {
			t.Fatal("checkpoint acknowledged an unfinished durability boundary", err)
		}
		checkObservedAssistSequence(t, s, Selector{NodeID: entry.NodeID, Container: entry.Container}, 0)
	}
	if attempts != 2 {
		t.Fatal("retry skipped durability", attempts)
	}
	var syncs, directories int
	s.archiveFault = func(at string) error {
		if at == "index.after-sync" {
			syncs++
		}
		if at == "index.after-directory-sync" {
			directories++
		}
		return nil
	}
	requireArchiveOK(t, checkpoint())
	if syncs != 1 || directories != 1 {
		t.Fatal("retry omitted index or directory sync", syncs, directories)
	}
	checkObservedAssistSequence(t, s, Selector{NodeID: entry.NodeID, Container: entry.Container}, 2)
	body, _, err := s.Read(t.Context(), "run", ReadRequest{})
	requireArchiveOK(t, err)
	if string(body) != "original error\nresuming step\n" {
		t.Fatal("retry duplicated checkpoint bytes", string(body))
	}
}

func TestAssistRetryAfterFinalCaptureDoesNotRestoreFollowing(t *testing.T) {
	s := newStore(t, 4096)
	entry := native("held")
	checkpoint := func() error {
		return s.Assist(t.Context(), "run", entry, AssistCapture{Source: io.NopCloser(strings.NewReader("original error\n")), Sequence: 1, Banner: "resuming step\n"})
	}
	requireArchiveOK(t, checkpoint())
	requireArchiveOK(t, Archive(t.Context(), s, SourceCapture{RunID: "run", Container: entry, Open: func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("original error\nfinal output\n")), nil
	}}))
	s.KeepFollowing("run", nil)
	requireArchiveOK(t, checkpoint())
	checkObservedAssistSequence(t, s, Selector{NodeID: entry.NodeID, Container: entry.Container}, 0)
	entries, err := s.Containers(t.Context(), "run")
	requireArchiveOK(t, err)
	if len(entries) != 1 || entries[0].State != Captured {
		t.Fatal("retry reopened final capture", entries)
	}
}
