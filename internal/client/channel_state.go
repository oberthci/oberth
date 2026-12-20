package client

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"golang.org/x/sys/unix"
)

var errChannelBusy = errors.New("channel lock is held")

type channelCursor struct {
	EventID    int64  `json:"event_id"`
	Sequence   uint64 `json:"sequence"`
	GapThrough int64  `json:"gap_through,omitempty"`
}

type channelCursorFile struct {
	channelCursor
	HoldReceipts []apicontract.ChannelHoldReceipt `json:"hold_receipts,omitempty"`
}

type channelDisk struct {
	path     string
	lock     *os.File
	cursor   channelCursor
	receipts []apicontract.ChannelHoldReceipt
	saved    bool
}

func openChannelDisk(config BridgeConfig) (*channelDisk, error) {
	dir, err := ProfileDir(config.Base, config.Profile)
	if err != nil {
		return nil, err
	}
	root, err := directory(dir, true)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	lock, err := root.OpenFile("channel.lock", os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, fileFailure(dir, "private", err)
	}
	disk := &channelDisk{path: filepath.Join(dir, "channel.json"), lock: lock}
	if !lockChannelCursor(lock) {
		disk.close()
		return nil, failure("channel_busy", errChannelBusy)
	}

	data, err := ReadPrivate(disk.path)
	if errors.Is(err, os.ErrNotExist) {
		return disk, nil
	}
	if err != nil {
		disk.close()
		return nil, err
	}
	var journal channelCursorFile
	if json.Unmarshal(data, &journal) != nil || journal.EventID < 0 || journal.GapThrough < 0 || len(journal.HoldReceipts) > 200 {
		disk.close()
		return nil, failure("channel_cursor", nil)
	}
	disk.cursor, disk.receipts, disk.saved = journal.channelCursor, journal.HoldReceipts, true
	return disk, nil
}

func lockChannelCursor(lock *os.File) bool {
	info, err := lock.Stat()
	return err == nil && info.Mode().IsRegular() && owned(info, 077) && unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
}

func (d *channelDisk) close() { _ = d.lock.Close() }

func (d *channelDisk) save(next channelCursor) error {
	return d.saveJournal(next, d.receipts)
}

func (d *channelDisk) saveJournal(next channelCursor, receipts []apicontract.ChannelHoldReceipt) error {
	data, _ := json.Marshal(channelCursorFile{channelCursor: next, HoldReceipts: receipts})
	if err := WritePrivate(d.path, data); err != nil {
		return err
	}
	d.cursor, d.receipts, d.saved = next, receipts, true
	return nil
}

// Stop after the first failure; both catch-up and the live read may observe
// revocation. The join in Bridge makes the final error safe to read at exit.
func (b *bridge) stopChannel(err error) {
	b.mu.Lock()
	if b.channelErr != nil {
		b.mu.Unlock()
		return
	}
	b.channelErr = err
	b.mu.Unlock()
	notice := channelNotice{
		Content: "Channel stopped. Restart it, then use channel_catch_up with the last received event_id.",
		Meta:    map[string]string{"kind": "channel_stopped"},
	}
	if errors.Is(err, errChannelBusy) {
		problem := failure("channel_busy", nil)
		notice.Content = problem.Reason() + " " + problem.Remedy()
	}
	if publicerr.Classify(err).Reason() == apicontract.AgentLeaseRequiredReason {
		notice.Content = "Channel stopped: it needs an agent lease. Run sh fetch-oberth --force, restart it, then use channel_catch_up with the last received event_id."
	}
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/claude/channel", "params": notice})
	_ = b.emit(b.backgroundCtx, data)
	b.cancel()
}
