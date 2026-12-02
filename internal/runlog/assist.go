package runlog

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/oberthci/oberth/internal/logcontract"
)

type AssistCapture struct {
	Source   io.ReadCloser
	Sequence int64
	Banner   string
	Gap      Gap
}

// Assist checkpoints the stopped command's cumulative source and server banner
// before dispatch. The source cursor lets final capture append only new output.
func (s *Store) Assist(ctx context.Context, id string, entry ContainerLog, input AssistCapture) error {
	if input.Source != nil {
		defer input.Source.Close()
	}
	if err := checkID(id); err != nil {
		return err
	}
	if (input.Source == nil && input.Gap.Detail == "") || input.Sequence < 1 || len(input.Banner) > logcontract.MaxAssistBannerBytes {
		return storage(invalidRetainedLogIndexReason, nil)
	}
	r := &Reservation{store: s, run: id, entry: entry}
	spool, err := r.stage(ctx, nil)
	if err != nil {
		return err
	}
	defer s.closeSpool(spool)
	result := captureResult{reason: incompleteReason, detail: input.Gap.Detail, unavailable: input.Source == nil}
	if input.Source != nil {
		result, err = r.readCapture(ctx, spool, CaptureRequest{Source: input.Source}, captureResult{})
		if err != nil {
			return err
		}
	}
	if result.reason != "" {
		input.Banner += "earlier output not retained\n"
	}
	return r.assistCheckpoint(ctx, stagedCapture{spool: spool, result: result, assist: &input})
}

func (r *Reservation) assistCheckpoint(ctx context.Context, input stagedCapture) error {
	s, id, entry := r.store, r.run, r.entry
	if err := s.lockWrite(ctx, id); err != nil {
		return err
	}
	defer s.unlock()
	saved, err := s.load(id)
	if err != nil {
		return err
	}
	if _, err = trackEntry(&saved, entry); err != nil {
		return err
	}
	at := position(saved, entry)
	if saved.Containers[at].AssistSequence >= input.assist.Sequence {
		return nil
	}
	if _, active := s.active.Load(copyKey(id, entry)); active {
		return storage(containerCaptureHasNoPendingReceiptReason, nil)
	}
	return r.commitBytes(saved, input)
}

func (r *Reservation) commitAssist(file *os.File, saved index, at int, input AssistCapture) error {
	if err := r.appendAssistText(file, &saved, input.Banner); err != nil {
		return err
	}
	saved.Containers[at].State = Following
	saved.Containers[at].AssistSequence = input.Sequence
	if err := r.store.save(r.run, saved); err != nil {
		return err
	}
	r.store.following.Store(copyKey(r.run, r.entry), true)
	return nil
}

func assistExit(code int) string { return fmt.Sprintf("##### Oberth step exited %d\n", code) }

func (r *Reservation) appendAssistText(file *os.File, saved *index, text string) error {
	start := saved.Size
	if start > 0 {
		last := []byte{0}
		if _, err := file.ReadAt(last, start-1); err != nil {
			return storage(cannotInspectRetainedLogReason, err)
		}
		if last[0] != '\n' {
			text = "\n" + text
		}
	}
	body := []byte(text)
	keep := min(int64(len(body)), max(0, r.store.limit-start))
	if _, err := file.Write(body[:keep]); err != nil {
		return storage(cannotAppendLogBytesReason, err)
	}
	if err := file.Sync(); err != nil {
		return storage(cannotSyncLogBytesReason, err)
	}
	if keep > 0 {
		saved.Segments = append(saved.Segments, segment{PodUID: r.entry.PodUID, Container: r.entry.Container, Start: start, End: start + keep, Banner: true})
	}
	saved.Size = start + keep
	if keep < int64(len(body)) {
		saved.Reason, saved.Detail = limitReason, limitDetail
	}
	return nil
}
