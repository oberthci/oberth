package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

type holdDeliveryKey struct{}
type holdDeliveryRecorder interface {
	RecordHoldDelivery(context.Context, apicontract.Caller, []model.HeldNotice, time.Time) error
}

func holdObservationCaller(c apicontract.Caller, req rpcRequest) apicontract.Caller {
	c.PassiveRead = observerRequest(req)
	if name, _ := req.RoutingName(); req.Method == "tools/call" && name == "events_wait" {
		_ = json.Unmarshal(req.Metadata().Meta[apicontract.ChannelWatchMeta], &c.ChannelWatch)
	}
	return c
}

func (s *Server) writeJSONBody(w http.ResponseWriter, r *http.Request, body []byte, reply jsonReply) {
	n, err := w.Write(body)
	if err != nil || n != len(body) || reply.status != 200 {
		return
	}
	resp, ok := reply.value.(rpcResponse)
	if ok && resp.Error == nil {
		s.holdAnswerWritten(r, resp.Result)
	}
}

func holdDeliveryType(operation string) string {
	switch operation {
	case "run_wait", "commit_wait":
		return "wait"
	default:
		return "notice"
	}
}

func (s *Server) holdAnswerWritten(r *http.Request, result any) {
	at := s.config.Runtime.Now().UTC()
	c, ok := r.Context().Value(holdDeliveryKey{}).(apicontract.Caller)
	if !ok || c.PassiveRead {
		return
	}
	recorder, ok := s.config.Observations.(holdDeliveryRecorder)
	if !ok {
		return
	}
	if task, ok := result.(apicontract.Task); ok {
		c.HoldDelivery = holdDeliveryType(task.Operation)
	}
	if c.ChannelWatch {
		c.HoldDelivery = model.HoldToldChannel
	}
	notices, events := deliveredHoldFacts(result, c.ChannelWatch)
	if len(notices) == 0 && len(events) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer cancel()
	if err := recorder.RecordHoldDelivery(ctx, c, notices, at); err != nil {
		s.config.FailureLog.Warn("Hold delivery receipt unavailable", "cause", err)
	}
	if eventsRecorder, ok := s.config.Observations.(interface {
		RecordHoldEventDelivery(context.Context, apicontract.Caller, []model.AgentEvent, time.Time) error
	}); ok && len(events) > 0 {
		if err := eventsRecorder.RecordHoldEventDelivery(ctx, c, events, at); err != nil {
			s.config.FailureLog.Warn("Hold event delivery receipt unavailable", "cause", err)
		}
	}
}

func deliveredHoldFacts(result any, channel bool) ([]model.HeldNotice, []model.AgentEvent) {
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, nil
	}
	var notices []model.HeldNotice
	if tool, ok := result.(toolResult); ok && channel {
		notices = append(notices, tool.openHoldDeliveries...)
	}
	var events []model.AgentEvent
	// A tool response and a Task result use at most two nested result envelopes.
	for range 3 {
		var wire struct {
			Result     json.RawMessage `json:"result"`
			Structured struct {
				Held   []model.HeldNotice `json:"held_notices"`
				Events []model.AgentEvent `json:"events"`
			} `json:"structuredContent"`
		}
		if json.Unmarshal(raw, &wire) != nil {
			return nil, nil
		}
		notices = append(notices, wire.Structured.Held...)
		for _, e := range wire.Structured.Events {
			if h, ok := deliveredHeldEvent(e); ok {
				notices = append(notices, h)
			} else if e.Kind == string(model.EventRunHeld) && e.ID > 0 {
				events = append(events, e)
			}
		}
		if len(wire.Result) == 0 {
			break
		}
		raw = wire.Result
	}
	return notices, events
}

func deliveredHeldEvent(e model.AgentEvent) (model.HeldNotice, bool) {
	var h model.HeldNotice
	ok := e.Kind == string(model.EventRunHeld) && json.Unmarshal(e.Data, &h) == nil && h.RunID == e.RunID
	return h, ok
}
