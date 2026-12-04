package argojob

import (
	"bufio"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"sync/atomic"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
)

type holdOwnerIdentity struct {
	process holdProcess
	dead    atomic.Bool
	last    atomic.Pointer[holdFrame] // Keep the verified generation abandonable.
}

func ownerChanged() error {
	err := publicerr.New(publicerr.InvalidTransition, "hold owner changed", model.HoldAbandonRemedy, nil)
	err.ID = "hold_owner_changed"
	return err
}

func isOwnerChanged(err error) bool {
	var p *publicerr.Error
	return errors.As(err, &p) && p.ID == "hold_owner_changed"
}

func (e *Executor) holdOwnerDead(uid string) bool {
	v, ok := e.holdOwners.Load(uid)
	return ok && v.(*holdOwnerIdentity).dead.Load()
}

func (e *Executor) changedOwnerHold(h *model.LiveHold) {
	h.State, h.AvailabilityUnknown = "closed", false
	if v, ok := e.holdOwners.Load(h.PodUID); ok {
		if last := v.(*holdOwnerIdentity).last.Load(); last != nil {
			applyHoldStatus(h, *last)
			h.State = "held"
		}
	}
	holdAvailability(h, ownerChanged())
}

func (e *Executor) holdOwnerIdentity(ctx context.Context, h model.LiveHold) (*holdOwnerIdentity, error) {
	if v, ok := e.holdOwners.Load(h.PodUID); ok {
		return v.(*holdOwnerIdentity), nil
	}
	// An unset TailLines starts at the head, not the last line. Limit both the
	// API response and our reader; never search later authored output for a marker.
	stream, err := e.config.Pods.Logs(ctx, h.PodName, core.PodLogOptions{Container: "main", LimitBytes: new(int64(128))})
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	line, err := bufio.NewReader(io.LimitReader(stream, 128)).ReadString('\n')
	process, parseErr := parseHoldProcess(line)
	if err != nil || parseErr != nil {
		return nil, publicerr.New(publicerr.Unavailable, "hold owner identity unavailable", model.HoldAbandonRemedy, errors.Join(err, parseErr))
	}
	value, _ := e.holdOwners.LoadOrStore(h.PodUID, &holdOwnerIdentity{process: process})
	return value.(*holdOwnerIdentity), nil
}

// Every hold exec authenticates before sending a request and checks the client's
// kernel-derived identity in the reply. A mismatch fences all later generations
// in this Pod, including operations already prepared before owner death.
func (e *Executor) execHold(ctx context.Context, h model.LiveHold, request ExecRequest) error {
	owner, err := e.holdOwnerIdentity(ctx, h)
	if err != nil {
		return err
	}
	if owner.dead.Load() {
		return ownerChanged()
	}
	options := []string{"--owner-pid", strconv.FormatInt(int64(owner.process.PID), 10), "--owner-start", strconv.FormatUint(owner.process.Start, 10)}
	request.Command = slices.Insert(slices.Clone(request.Command), 4, options...)
	tail := &holdTail{out: &boundedOutput{}, limit: maxHoldFrame + 4096}
	request.Err = io.MultiWriter(request.Err, tail)
	err = e.config.Pods.Exec(ctx, request)
	frame, _, ok := holdReply(tail.body)
	if ok && frame.Owner != owner.process || owner.dead.Load() {
		owner.dead.Store(true)
		return ownerChanged()
	}
	return err
}
