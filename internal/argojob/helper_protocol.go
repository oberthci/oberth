package argojob

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"k8s.io/utils/clock"
)

const holdBinary = "/oberth-hold/bin/oberth-hold"
const holdState = "/oberth-hold/state"
const maxHoldFrame = assistpatch.MaxWire
const holdProtocol = 3

type holdRequest struct {
	Version        int                  `json:"v"`
	Stdin          string               `json:"stdin,omitempty"`
	ReadStdin      bool                 `json:"-"`
	Op             string               `json:"op"`
	UID            string               `json:"uid"`
	ExpectS        *int64               `json:"expect_s,omitempty"`
	TimeoutMS      int64                `json:"timeout_ms,omitempty"`
	Argv           []string             `json:"argv,omitempty"`
	Generation     int64                `json:"generation"`
	OperationID    string               `json:"operation_id"`
	Submission     *assistpatch.Capture `json:"submission,omitempty"`
	ManifestDigest string               `json:"manifest_digest,omitempty"`
	FixSHA         string               `json:"fix_sha,omitempty"`
}
type holdFrame struct {
	PatchOnly         bool               `json:"patch_only,omitempty"`
	StdinLimit        int                `json:"stdin_limit,omitempty"`
	Generation        int64              `json:"generation"`
	OperationID       string             `json:"operation_id"`
	Results           []model.HoldResult `json:"results,omitempty"`
	Type              string             `json:"t"`
	Data              []byte             `json:"d,omitempty"`
	Code              int                `json:"code,omitempty"`
	Reason            string             `json:"reason,omitempty"`
	Detail            string             `json:"detail,omitempty"`
	Refusal           string             `json:"refusal,omitempty"`
	Checking          bool               `json:"checking,omitempty"`
	Remedy            string             `json:"remedy,omitempty"`
	OfferedAt         time.Time          `json:"offered_at,omitzero"`
	HeldSince         time.Time          `json:"heldSince,omitzero"`
	OpenBy            time.Time          `json:"open_by,omitzero"`
	TTL               int64              `json:"ttl,omitempty"`
	ClockReason       string             `json:"clock_reason,omitempty"`
	TTLPaused         bool               `json:"ttl_paused,omitempty"`
	RemainingMS       int64              `json:"remaining_ms,omitempty"`
	OpenedMS          int64              `json:"opened_ms,omitempty"`
	CommandDurationMS int64              `json:"command_duration_ms,omitempty"`
	OriginalExit      int                `json:"original_exit,omitempty"`
}

func readHoldFrame(r io.Reader, v any) error {
	var size [4]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(size[:])
	if n == 0 || n > maxHoldFrame {
		return errors.New("invalid frame size")
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}
func writeHoldFrame(w io.Writer, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(body)))
	if n, e := w.Write(size[:]); e != nil {
		return e
	} else if n != len(size) {
		return io.ErrShortWrite
	}
	n, err := w.Write(body)
	if err == nil && n != len(body) {
		return io.ErrShortWrite
	}
	return err
}

type holdStream struct {
	mu          sync.Mutex
	conn        net.Conn
	sent        int
	generation  int64
	operationID string
	final       bool
}

// Socket deadlines use real time independently of logical hold budgets.
func holdSocketDeadline() time.Time {
	return (clock.RealClock{}).Now().Add(time.Second)
}

func (s *holdStream) send(f holdFrame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f.Generation == 0 {
		f.Generation = s.generation
	}
	if f.OperationID == "" {
		f.OperationID = s.operationID
	}
	if s.final {
		return net.ErrClosed
	}
	if f.Type != "out" && f.Type != "err" {
		s.final = true
	}
	_ = s.conn.SetWriteDeadline(holdSocketDeadline())
	return writeHoldFrame(s.conn, f)
}
func (s *holdStream) output(kind string, p []byte) error {
	s.mu.Lock()
	n := min(len(p), max(0, MaxExecOutput-s.sent))
	s.sent += n
	s.mu.Unlock()
	if n == 0 {
		return nil
	}
	return s.send(holdFrame{Type: kind, Data: p[:n]})
}
func holdFrameCode(f holdFrame) int {
	switch f.Type {
	case "exit":
		return f.Code
	case "held", "rerunning", "result":
		return 0
	case "refused":
		return 120
	case "timeout":
		return 121
	case "closed":
		return 122
	case "start_failed":
		return 123
	default:
		return 124
	}
}
