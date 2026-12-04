package fake

import (
	"bytes"
	"encoding/json"
	"io"
)

// holdClientReply models the exec client's kernel-derived reply metadata,
// independent of the mocked socket owner's wire payload.
type holdClientReply struct {
	out    io.Writer
	prefix bool
}

func (w *holdClientReply) Write(p []byte) (int, error) {
	n := len(p)
	start := bytes.LastIndex(p, []byte("oberth-hold: "))
	if start >= 0 {
		start += len("oberth-hold: ")
	} else if w.prefix {
		start = 0
	}
	w.prefix = bytes.HasSuffix(p, []byte("oberth-hold: "))
	if start >= 0 {
		var frame map[string]json.RawMessage
		if json.Unmarshal(p[start:], &frame) == nil && frame != nil {
			frame["owner"] = json.RawMessage(`{"pid":1,"start":1}`)
			body, err := json.Marshal(frame)
			if err != nil {
				return 0, err
			}
			p = append(append(bytes.Clone(p[:start]), body...), '\n')
		}
	}
	_, err := w.out.Write(p)
	return n, err
}
