package stateport

import "github.com/oberthci/oberth/internal/stepmodel"

const (
	NativeTimingBatchLimit = 8
	NativeTimingKeys       = 2048
	NativeTimingBytes      = 8 << 10 // Four attempts and eight causes with production names.
	NativeDetailBytes      = 16 << 10
	NativeDictionaryBytes  = 256 << 10
)

type NativeTimingBatch struct {
	RunID    string
	Workflow stepmodel.NativeTiming
	Steps    map[string]stepmodel.NativeTiming
	Details  []NativeDetail
}

// NativeDetail is internal evidence. Public reads never return its digest/text.
type NativeDetail struct {
	Digest      string `json:"digest"`
	Bytes       int    `json:"bytes"`
	Message     string `json:"message,omitempty"`
	NotRetained bool   `json:"not_retained,omitempty"`
}
