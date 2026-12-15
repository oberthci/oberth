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
	notices := deliveredHolds(result)
	if len(notices) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer cancel()
	if err := recorder.RecordHoldDelivery(ctx, c, notices, at); err != nil {
		s.config.FailureLog.Warn("Hold delivery receipt unavailable", "cause", err)
	}
}

func deliveredHolds(result any) []model.HeldNotice {
	raw, err := json.Marshal(result)
	if err != nil {
		return nil
	}
	var notices []model.HeldNotice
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
			return nil
		}
		notices = append(notices, wire.Structured.Held...)
		for _, e := range wire.Structured.Events {
			if h, ok := deliveredHeldEvent(e); ok {
				notices = append(notices, h)
			}
		}
		if len(wire.Result) == 0 {
			break
		}
		raw = wire.Result
	}
	return notices
}

func deliveredHeldEvent(e model.AgentEvent) (model.HeldNotice, bool) {
	var h model.HeldNotice
	ok := e.Kind == string(model.EventRunHeld) && json.Unmarshal(e.Data, &h) == nil && h.RunID == e.RunID
	return h, ok
}
