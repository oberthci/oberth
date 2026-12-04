package argojob

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	pod, err := e.config.Pods.Get(ctx, h.PodName, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	var startedAt time.Time
	if pod != nil && string(pod.UID) == h.PodUID {
		for _, c := range pod.Status.ContainerStatuses {
			if c.Name == "main" && c.State.Running != nil {
				startedAt = c.State.Running.StartedAt.Time
			}
		}
	}
	// An unset TailLines starts at the head, not the last line. Limit both the
	// API response and our reader. The timestamp rejects rotated log heads,
	// including after a server restart, without persisting the identity.
	stream, err := e.config.Pods.Logs(ctx, h.PodName, core.PodLogOptions{Container: "main", LimitBytes: new(int64(128)), Timestamps: true})
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	line, err := bufio.NewReader(io.LimitReader(stream, 128)).ReadString('\n')
	process, parseErr := parseHoldOwnerLog(line, startedAt)
	if err != nil || parseErr != nil {
		return nil, publicerr.New(publicerr.InvalidTransition, "hold owner unverified", model.HoldAbandonRemedy, errors.Join(err, parseErr))
	}
	value, _ := e.holdOwners.LoadOrStore(h.PodUID, &holdOwnerIdentity{process: process})
	return value.(*holdOwnerIdentity), nil
}

func parseHoldOwnerLog(line string, startedAt time.Time) (holdProcess, error) {
	stamp, marker, ok := strings.Cut(line, " ")
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if !ok || err != nil || startedAt.IsZero() || at.Before(startedAt) || at.After(startedAt.Add(2*time.Second)) {
		return holdProcess{}, fmt.Errorf("hold owner unverified")
	}
	return parseHoldProcess(marker)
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
	if tail.frames > 1 {
		return publicerr.New(publicerr.InvalidTransition, "hold reply malformed", model.HoldAbandonRemedy, nil)
	}
	frame, _, ok := holdReply(tail.body)
	if ok && frame.Owner != owner.process || owner.dead.Load() {
		owner.dead.Store(true)
		return ownerChanged()
	}
	return err
}
