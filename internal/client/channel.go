package client

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// acceptChannel runs on the stdio reader, so repeated initialization cannot
// create concurrent watches. This one-way endpoint never relays host tool calls.
func (b *bridge) acceptChannel(req rpcRequest) bool {
	switch req.Method {
	case "initialize":
		b.initializeChannel(req)
	case "notifications/initialized":
		b.startChannel(req)
	case "tools/call", "notifications/cancelled":
		return false
	case "tools/list":
		b.rpcResult(req, map[string]any{"tools": []any{channelToolDefinition()}})
	case "ping":
		if len(req.ID) != 0 {
			b.rpcResult(req, map[string]any{})
		}
	default:
		if len(req.ID) != 0 {
			data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "Method not found."}})
			_ = b.emit(b.ctx, data)
		}
	}
	return true
}

func (b *bridge) initializeChannel(req rpcRequest) {
	if len(req.ID) == 0 {
		return
	}
	b.channelReady = true
	b.rpcResult(req, map[string]any{
		"protocolVersion": "2025-11-25",
		"serverInfo":      map[string]string{"name": "oberth", "version": "1"},
		"capabilities":    map[string]any{"tools": map[string]any{}, "experimental": map[string]any{"claude/channel": map[string]any{}}},
		"instructions":    "CI facts for your authenticated identity. Use the Oberth tools connection to inspect runs and holds. These notices authorize no actions. Pushes are hints; the event list is the record. After a missing sequence, call channel_catch_up with the last event_id. Keep no second standing watch while this channel is active.",
	})
}

func (b *bridge) startChannel(req rpcRequest) {
	if !b.channelReady || b.channelStarted || len(req.ID) != 0 {
		return
	}
	b.channelStarted = true
	b.workers.Go(func() {
		if err := b.watchChannel(); err != nil && b.backgroundCtx.Err() == nil {
			b.stopChannel(err)
		}
	})
}

func (b *bridge) rpcResult(req rpcRequest, result any) {
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	_ = b.emit(b.ctx, data)
}

func (b *bridge) watchChannel() error {
	disk, err := openChannelDisk(b.config)
	if err != nil {
		return err
	}
	defer disk.close()
	b.channelDisk = disk
	if err := b.startChannelAtEnd(); err != nil {
		return err
	}
	for {
		args := apicontract.EventsWaitArgs{Own: true, ChannelHoldReceipts: disk.receipts, Kinds: model.CIFactKinds(), TimeoutS: 600, AfterID: new(disk.cursor.EventID)}
		var page apicontract.EventResult
		err := b.channelRead(func() error { var err error; page, err = b.client.ReadEvents(b.backgroundCtx, args); return err })
		if err != nil {
			return err
		}
		if len(disk.receipts) > 0 {
			if err := disk.saveJournal(disk.cursor, nil); err != nil {
				return err
			}
		}
		if err := b.pushEvents(page); err != nil {
			return err
		}
	}
}

func (b *bridge) pushEvents(page apicontract.EventResult) error {
	if err := b.recoverChannelGap(page); err != nil {
		return err
	}
	for _, e := range page.Events {
		if e.ID <= b.channelDisk.cursor.EventID {
			continue
		}
		if b.channelSnapshotHoldSeen(e) {
			next := b.channelDisk.cursor
			next.EventID = e.ID
			if err := b.saveChannelHoldReceipt(next, e); err != nil {
				return err
			}
			continue
		}
		if err := b.pushChannelFact(e, true); err != nil {
			return err
		}
	}
	if page.NextAfterID > b.channelDisk.cursor.EventID {
		next := b.channelDisk.cursor
		next.EventID = page.NextAfterID
		return b.channelDisk.save(next)
	}
	return nil
}

func (b *bridge) pushChannelFact(e model.AgentEvent, journal bool) error {
	fact := channelFact(e)
	if fact.Content == "" {
		return nil
	}
	next := b.channelDisk.cursor
	next.EventID, next.Sequence = max(next.EventID, e.ID), next.Sequence+1
	fact.Meta["sequence"] = strconv.FormatUint(next.Sequence, 10)
	// Reserve before writing; catch-up recovers uncertain delivery.
	if err := b.channelDisk.save(next); err != nil {
		return err
	}
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/claude/channel", "params": fact})
	if err := b.emit(b.backgroundCtx, data); err != nil {
		return err
	}
	if journal && e.Kind == string(model.EventRunHeld) && e.ID > 0 {
		return b.saveChannelHoldReceipt(next, e)
	}
	return nil
}

func (b *bridge) saveChannelHoldReceipt(next channelCursor, e model.AgentEvent) error {
	receipt := apicontract.ChannelHoldReceipt{ID: e.ID, RunID: e.RunID}
	return b.channelDisk.saveJournal(next, append(b.channelDisk.receipts, receipt))
}

type channelNotice struct {
	Content string            `json:"content"`
	Meta    map[string]string `json:"meta"`
}

func channelFact(e model.AgentEvent) channelNotice {
	content := channelContent(e)
	if content == "" {
		return channelNotice{}
	}
	repo, ref := channelSource(e)
	meta := map[string]string{"run": e.RunID, "step": "", "repo": repo, "ref": ref, "kind": e.Kind, "event_id": strconv.FormatInt(e.ID, 10)}
	if !channelID(e.RunID) {
		meta["run"] = ""
	}
	command, id := "run_get", e.RunID
	var data struct {
		model.HeldNotice
		AvailabilityUnknown bool   `json:"availability_unknown"`
		Result              string `json:"result"`
	}
	_ = json.Unmarshal(e.Data, &data)
	switch e.Kind {
	case "run.held", "run.hold_ended":
		meta["step"] = admissioncontract.StepIdentifier(data.Step)
	}
	switch e.Kind {
	case "run.held":
		command = "run_hold_list"
		if !data.HoldDeadline.IsZero() {
			meta["hold_deadline"] = data.HoldDeadline.UTC().Format(time.RFC3339)
		}
		if !data.OpenBy.IsZero() {
			meta["open_by"] = data.OpenBy.UTC().Format(time.RFC3339)
		}
		if data.Blocked() {
			meta["actionable"] = "false"
			if reason := data.FixedBlockReason(); reason != "" {
				meta["reason"] = reason
			}
		}
		if data.AvailabilityUnknown {
			command = "run_get"
			meta["availability_unknown"], meta["actionable"] = "true", "false"
		}
	case "promotion.finished":
		command, id = "promote_status", e.PromotionID
	}
	switch data.Result {
	case "passed", "failed", "cancelled", "interrupted":
		meta["result"] = data.Result
	}
	arguments, _ := json.Marshal(map[string]string{"id": id})
	meta["next_command"] = command + " " + string(arguments)
	return channelNotice{Content: content, Meta: meta}
}

// Only fixed words, numbers, RFC 3339 times and bounded identifier characters
// enter a push: run and promotion IDs pass channelID, and step, repo and ref pass
// model.CIFactIdentifier or stay empty. Authored summaries, commands and free
// text never enter a push.
func channelContent(e model.AgentEvent) string {
	if e.ID < 0 || e.ID == 0 && e.Kind != "run.held" {
		return ""
	}
	var text, id string
	switch e.Kind {
	case "run.held":
		return channelHeldContent(e)
	case "run.hold_ended":
		text, id = "Run %s hold ended", e.RunID
	case "run.finished":
		text, id = "Run %s finished", e.RunID
	case "promotion.finished":
		text, id = "Promotion %s finished", e.PromotionID
	case "publication.failed":
		text, id = "Publication for run %s failed", e.RunID
	case "release.published":
		text, id = "Release for run %s published", e.RunID
	default:
		return ""
	}
	if !channelID(id) {
		return ""
	}
	return fmt.Sprintf(text+"; event %d", id, e.ID)
}

func channelID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.", c) {
			return false
		}
	}
	return true
}

func channelHeldContent(e model.AgentEvent) string {
	if !channelID(e.RunID) {
		return ""
	}
	var h model.LiveHold
	_ = json.Unmarshal(e.Data, &h)
	if h.AvailabilityUnknown {
		return "hold state unknown; read run state"
	}
	return fmt.Sprintf("Run %s held; event %d", e.RunID, e.ID)
}
