package client

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// acceptChannel runs on the stdio reader, so repeated initialization cannot
// create concurrent watches. Only the two local channel tools accept calls.
func (b *bridge) acceptChannel(req rpcRequest) bool {
	if len(req.ID) == 0 {
		if req.Method == "notifications/initialized" {
			b.startChannel("initialize")
		}
		return req.Method != "notifications/cancelled"
	}
	switch req.Method {
	case "initialize", "server/discover":
		b.initializeChannel(req)
	case listenMethod:
		if b.channelInit == "server/discover" && isListen(req) {
			b.startChannel("server/discover")
			return false
		}
		b.rpcError(req.ID, -32602, failure("bridge_input", nil))
	case "tools/call":
		return false
	case "tools/list":
		b.rpcResult(req, map[string]any{"tools": channelTools()})
		b.startChannel("server/discover")
	case "ping":
		b.rpcResult(req, map[string]any{})
	default:
		b.channelMethodMissing(req)
	}
	return true
}

func (b *bridge) channelMethodMissing(req rpcRequest) {
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "Method not found."}})
	_ = b.emit(b.ctx, data)
}

func (b *bridge) initializeChannel(req rpcRequest) {
	if b.channelInit == "" {
		b.channelInit = req.Method
		var init struct{ ClientInfo json.RawMessage }
		if req.Method == "server/discover" {
			init.ClientInfo = req.Metadata().Meta[apicontract.ClientInfoMeta]
		} else {
			_ = json.Unmarshal(req.Params, &init)
		}
		if b.client != nil {
			b.client.channelInfo.Store(&init.ClientInfo)
		}
	}
	info := map[string]string{"name": "oberth", "version": "1"}
	result := map[string]any{
		"capabilities": map[string]any{"tools": map[string]any{}, "experimental": map[string]any{"claude/channel": map[string]any{}}},
		"instructions": "CI facts and assigned issues for your authenticated identity. Notices grant no consent. For an authorized hold use channel_reply with its run as id, step, pod_uid, hold_generation and a short public note instead of run_hold_claim. Inspect and repair through the Oberth tools connection. Pushes are hints; the event list is the record. After a missing sequence, call channel_catch_up with the last event_id.",
	}
	if req.Method == "server/discover" {
		result["supportedVersions"] = []string{apicontract.ProtocolVersion}
		result["_meta"] = map[string]any{serverInfoMeta: info}
	} else {
		result["protocolVersion"] = "2025-11-25"
		result["serverInfo"] = info
	}
	b.rpcResult(req, result)
}

// A discovery-only host does not send notifications/initialized. Wait
// for its first tools listing or subscription before delivering notices.
func (b *bridge) startChannel(handshake string) {
	if b.channelInit != handshake || b.channelStarted {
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
	// Let each server select the owned events it supports. channelFact
	// limits the vocabulary on both live and history reads.
	for {
		args := apicontract.EventsWaitArgs{Own: true, ChannelHoldReceipts: disk.receipts, TimeoutS: 600, AfterID: new(disk.cursor.EventID)}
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
	if fact.Content == "" || journal && e.Kind == "run.held" && fact.Meta["reason"] == model.HoldResumeRecordedReason {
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

// channelHold is the data of a held event or of its end.
type channelHold struct {
	model.HeldNotice
	AvailabilityUnknown bool   `json:"availability_unknown"`
	Result              string `json:"result"`
	HeldAgain           bool   `json:"held_again"`
}

// failedAgain: the helper counts a new generation only after a resumed command failed.
func (h channelHold) failedAgain() bool { return !h.AvailabilityUnknown && h.Generation > 1 }

func channelFact(e model.AgentEvent) channelNotice {
	if e.Kind == string(model.EventIssueAssigned) {
		return assignedIssueNotice(e)
	}
	content := channelContent(e)
	if content == "" {
		return channelNotice{}
	}
	repo, ref := channelSource(e)
	meta := map[string]string{"run": e.RunID, "step": "", "repo": repo, "ref": ref, "kind": e.Kind, "event_id": strconv.FormatInt(e.ID, 10)}
	if !channelID(e.RunID) {
		meta["run"] = ""
	}
	command, arguments := "run_get", map[string]any{"id": e.RunID}
	var data channelHold
	_ = json.Unmarshal(e.Data, &data)
	switch e.Kind {
	case "run.held":
		channelHoldMeta(meta, data)
		command = channelHeldMeta(meta, data)
		if command == "run_hold_claim" {
			arguments["step"], arguments["hold_generation"] = meta["step"], data.Generation
			arguments["pod_uid"] = meta["pod_uid"]
			meta["reply_tool"] = "channel_reply"
		}
	case "run.hold_ended":
		channelHoldMeta(meta, data)
		if stepmodel.HoldLossReason(data.Reason) {
			meta["reason"] = data.Reason
		}
	case "promotion.finished":
		command, arguments["id"] = "promote_status", e.PromotionID
	}
	if result := channelResult(e.Kind, data); result != "" {
		meta["result"] = result
	}
	call, _ := json.Marshal(arguments)
	meta["next_command"] = command + " " + string(call)
	return channelNotice{Content: content, Meta: meta}
}

func assignedIssueNotice(e model.AgentEvent) channelNotice {
	if e.ID <= 0 || e.IssueID <= 0 {
		return channelNotice{}
	}
	repo, _ := channelSource(e)
	meta := map[string]string{"kind": e.Kind, "repo": repo, "issue_id": strconv.FormatInt(e.IssueID, 10),
		"event_id": strconv.FormatInt(e.ID, 10), "next_command": fmt.Sprintf(`issue_get {"id":%d}`, e.IssueID)}
	return channelNotice{Content: fmt.Sprintf("Assigned issue #%d updated; event %d", e.IssueID, e.ID), Meta: meta}
}

func channelHoldMeta(meta map[string]string, h channelHold) {
	meta["step"] = admissioncontract.StepIdentifier(h.Step)
	if h.Generation < 1 {
		return
	}
	meta["hold_generation"] = strconv.FormatInt(h.Generation, 10)
	if channelID(h.PodUID) {
		meta["pod_uid"] = h.PodUID
	}
}

// channelHeldMeta returns the next call: a claim when the notice holds all it needs.
func channelHeldMeta(meta map[string]string, h channelHold) string {
	if !h.HoldDeadline.IsZero() {
		meta["hold_deadline"] = h.HoldDeadline.UTC().Format(time.RFC3339)
	}
	if !h.OpenBy.IsZero() {
		meta["open_by"] = h.OpenBy.UTC().Format(time.RFC3339)
	}
	if h.Blocked() {
		meta["actionable"] = "false"
		if reason := h.FixedBlockReason(); reason != "" {
			meta["reason"] = reason
		}
	}
	if h.AvailabilityUnknown {
		meta["availability_unknown"], meta["actionable"] = "true", "false"
		return "run_get"
	}
	if h.Actionable && h.Generation > 0 && meta["step"] != "" && meta["pod_uid"] != "" {
		return "run_hold_claim"
	}
	return "run_hold_list"
}

// channelResult passes only the words that its kind of event can carry.
func channelResult(kind string, h channelHold) string {
	switch kind {
	case "run.held":
		if h.failedAgain() {
			return stepmodel.HoldResumedFailed
		}
	case "run.hold_ended":
		if h.Result == string(stepmodel.StepFailed) || h.Result != "" && stepmodel.HoldEndOutcome(h.Result) == h.Result {
			return h.Result
		}
	default:
		switch h.Result {
		case "passed", "failed", "cancelled", "interrupted":
			return h.Result
		}
	}
	return ""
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
		return channelHoldEndContent(e)
	case "run.finished":
		text, id = "Run %s finished", e.RunID
	case "promotion.finished":
		text, id = "Promotion %s finished", e.PromotionID
	case "publication.failed":
		text, id = "Publication for run %s failed", e.RunID
	case "review.recorded":
		text, id = "Review recorded for run %s", e.RunID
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
	var h channelHold
	_ = json.Unmarshal(e.Data, &h)
	switch step := channelHeldStep(e.RunID, h); {
	case h.AvailabilityUnknown:
		return "hold state unknown; read run state"
	case h.failedAgain():
		return fmt.Sprintf("%s failed after the resume and is held again; event %d", step, e.ID)
	default:
		return fmt.Sprintf("Run %s held; event %d", e.RunID, e.ID)
	}
}

func channelHeldStep(run string, h channelHold) string {
	return "Run " + run + " step " + cmp.Or(admissioncontract.StepIdentifier(h.Step), "unknown")
}

// channelHoldEndContent is empty for a step held again: the notice of its next
// generation says both, and one notice wakes the agent once.
func channelHoldEndContent(e model.AgentEvent) string {
	var h channelHold
	_ = json.Unmarshal(e.Data, &h)
	if !channelID(e.RunID) || h.HeldAgain {
		return ""
	}
	text := "hold ended"
	switch result := channelResult(e.Kind, h); result {
	case stepmodel.HoldResumedPassed:
		text = "passed after the resume"
	case stepmodel.HoldResumedFailed:
		text = "failed after the resume"
	case stepmodel.HoldResumed:
		text = "resumed, result unknown"
	case string(stepmodel.StepFailed):
		text = "hold lost"
	case "":
	default:
		text = "hold " + result
	}
	return fmt.Sprintf("%s %s; event %d", channelHeldStep(e.RunID, h), text, e.ID)
}
