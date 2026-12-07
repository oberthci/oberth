package runlog

import (
	"encoding/json"
	"testing"
)

func TestFinishedTailKeepsReleasedWireShape(t *testing.T) {
	s := newStore(t, 4096)
	capture(t, s, native("one"), "finished output\n")
	for _, selector := range []Selector{{Step: "build", StepSet: true}, {}} {
		body, meta, err := s.Read(t.Context(), "run", ReadRequest{Selector: selector, Filter: Filter{Tail: true}})
		if err != nil || string(body) != "finished output\n" {
			t.Fatal("finished tail changed content", string(body), err)
		}
		wire, err := json.Marshal(meta)
		if err != nil {
			t.Fatal(err)
		}
		const released = `{"follow_skip_bytes":16,"copying":false,"follow":false,"scan_limit_bytes":4194304,"total_lines":1,"matched_lines":1,"returned_lines":1,"tail":true,"truncated":false,"bytes":16,"line_numbers":[1],"line_offsets":[0],"scan_complete":true,"bytes_exact":true,"scanned_bytes":16,"withheld_bytes":0,"withheld_lines":0,"omitted_long_lines":0,"has_more":false,"next_byte_offset":0}`
		if string(wire) != released {
			t.Errorf("finished tail changed released JSON: %s", wire)
		}
	}
}

func TestActiveTailKeepsAbsoluteSnapshotEnd(t *testing.T) {
	for _, state := range []CaptureState{Following, Copying, Waiting, Captured} {
		t.Run(string(state), func(t *testing.T) {
			s := activeTailStore(t, state)
			request := ReadRequest{Selector: Selector{Step: "build"}, RunActive: state == Captured, Filter: Filter{Tail: true, Limit: 1}}
			body, meta, err := s.Read(t.Context(), "run", request)
			assertActiveTailPage(t, body, meta, err)
			if meta.Follow != (state == Following) || meta.Copying != (state == Copying) || meta.Waiting != (state == Waiting) {
				t.Fatal("fixture did not retain the selected capture state", meta)
			}
			request.Filter.Tail = false
			_, meta, err = s.Read(t.Context(), "run", request)
			if err != nil || meta.EndByteOffset != 0 {
				t.Fatal("forward read acquired a tail coordinate", meta, err)
			}
		})
	}
}

func activeTailStore(t *testing.T, state CaptureState) *Store {
	t.Helper()
	s := newStore(t, 4096)
	prefix := native("other")
	prefix.Step = "other"
	capture(t, s, prefix, "other source\n")
	capture(t, s, native("one"), "earlier\ninitial\n")
	if state == Captured {
		return s
	}
	entry := native("next")
	entry.State = state
	if state == Copying {
		if _, err := s.Reserve(t.Context(), "run", entry); err != nil {
			t.Fatal(err)
		}
	} else if err := s.Track(t.Context(), "run", []ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
	return s
}

func assertActiveTailPage(t *testing.T, body []byte, meta Meta, err error) {
	t.Helper()
	if err != nil || string(body) != "initial\n" || !meta.HasMore || meta.EndByteOffset != 29 || meta.NextByteOffset != 21 || meta.Bytes != 16 {
		t.Fatal("active tail lost its absolute end", string(body), meta, err)
	}
}
