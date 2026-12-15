package client

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/oberthci/oberth/internal/apicontract"
)

// Reserve the recovery boundary and notice before writing. Retained facts still
// pass through pushEvents; a restart never repeats an announced loss range.
func (b *bridge) recoverChannelGap(page apicontract.EventResult) error {
	disk := b.channelDisk
	if !page.Gap || page.NextAfterID <= disk.cursor.EventID {
		return nil
	}
	after := disk.cursor.EventID
	next := disk.cursor
	next.EventID = page.NextAfterID
	if len(page.Events) > 0 {
		next.EventID = max(after, page.Events[0].ID-1)
	}
	through := max(page.LatestID, page.NextAfterID)
	announce := through > next.GapThrough
	if announce {
		next.GapThrough, next.Sequence = through, next.Sequence+1
	}
	if err := disk.save(next); err != nil {
		return err
	}
	if !announce {
		return nil
	}
	command := fmt.Sprintf(`channel_catch_up {"event_id":%d}`, after)
	notice := channelNotice{
		Content: fmt.Sprintf("Facts lost between cursor %d and %d; read %s", after, through, command),
		Meta:    map[string]string{"run": "", "step": "", "kind": "history_gap", "event_id": strconv.FormatInt(next.EventID, 10), "sequence": strconv.FormatUint(next.Sequence, 10), "next_command": command},
	}
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/claude/channel", "params": notice})
	return b.emit(b.backgroundCtx, data)
}
