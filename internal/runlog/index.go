package runlog

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

func (s *Store) load(id string) (index, error) {
	empty := index{RunID: id, Containers: []ContainerLog{}}
	data, err := s.indexBytes(id)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	saved, err := decodeIndex(data, id)
	if err == nil && s.owner != nil && saved.Generation == 0 {
		saved.CompletionUnknown = true
	}
	return saved, err
}

func (s *Store) indexBytes(id string) ([]byte, error) {
	name := id + ".index.json"
	directory, err := s.root.Open(".")
	if err != nil {
		return nil, storage(cannotOpenLogIndexReason, err)
	}
	defer func() { _ = directory.Close() }()
	// Root.OpenFile resolves links; openat keeps the final component unfollowed.
	fd, err := unix.Openat(int(directory.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err != nil {
		return nil, storage(cannotOpenLogIndexReason, err)
	}
	file := os.NewFile(uintptr(fd), name)
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, storage(invalidLogIndexFileOrSizeReason, err)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxIndexBytes+1))
	if err != nil || len(data) > maxIndexBytes {
		return nil, storage(cannotReadLogIndexReason, err)
	}
	return data, nil
}
func decodeIndex(data []byte, id string) (index, error) {
	empty := index{}
	var saved index
	if err := json.Unmarshal(data, &saved); err != nil || !validIndexHeader(saved, id) {
		return empty, storage(invalidRetainedLogIndexReason, err)
	}
	if !validSourceSpans(saved) {
		return empty, storage(invalidRetainedContainerSpanReason, nil)
	}
	for _, receipt := range saved.Infrastructure {
		if !receipt.valid() || receipt.RunID != id {
			return empty, storage(invalidRetainedLogIndexReason, nil)
		}
	}
	return saved, nil
}
func (s *Store) save(id string, saved index) error {
	if generation, ok := s.admitted[id]; ok {
		saved.Generation = generation
	}
	data, err := json.Marshal(saved)
	if err != nil || len(data) > maxIndexBytes {
		return storage(logIndexExceedsIts8MiBLimitReason, err)
	}
	name := ".index-" + rand.Text()
	file, err := s.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return storage(cannotStageLogIndexReason, err)
	}
	defer func() { _ = file.Close(); _ = s.root.Remove(name) }()
	if err := s.archiveOperation("index", "write", func() error { _, err := file.Write(data); return err }); err != nil {
		return storage(cannotWriteLogIndexReason, err)
	}
	if err := s.archiveOperation("index", "sync", file.Sync); err != nil {
		return storage(cannotSyncLogIndexReason, err)
	}
	if err := file.Close(); err != nil {
		return storage(cannotCloseLogIndexReason, err)
	}
	if err := s.archiveOperation("index", "rename", func() error { return s.root.Rename(name, id+".index.json") }); err != nil {
		return storage(cannotPublishLogIndexReason, err)
	}
	return s.archiveOperation("index", "directory-sync", s.syncDirectory)
}

func (s *Store) syncDirectory() error {
	directory, err := s.root.Open(".")
	if err != nil {
		return storage(cannotOpenLogDirectoryForSyncReason, err)
	}
	defer func() { _ = directory.Close() }()
	if err = directory.Sync(); err != nil {
		return storage(cannotSyncLogDirectoryReason, err)
	}
	return nil
}

func validIndexHeader(saved index, id string) bool {
	return saved.RunID == id && saved.Size >= 0 && saved.Generation >= 0 && saved.PendingDeliveries >= 0 && validPendingSources(saved)
}

func validSourceSpans(saved index) bool {
	for _, entry := range saved.Containers {
		if entry.Start < 0 || entry.End < entry.Start || entry.End > saved.Size || entry.SourceBytes < 0 || entry.SourceGeneration < 0 || entry.AssistSequence < 0 {
			return false
		}
	}
	return validContinuationSpans(saved)
}

func validContinuationSpans(saved index) bool {
	for _, part := range saved.Segments {
		if part.Start < 0 || part.End <= part.Start || part.End > saved.Size {
			return false
		}
	}
	return true
}
