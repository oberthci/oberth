// Package assistpatch captures held edits and composes bounded source overlays.
//
// Spec: docs/plans/c6-source-delivery.md#checkout-snapshot
package assistpatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

const (
	MaxFiles      = 256
	MaxFile       = 5 << 20
	MaxBytes      = 7 << 20 // Each complete preimage/replacement set.
	MaxPatchBytes = 4 << 20 // Exported diff, independent of file bodies.
	MaxInventory  = sourcecontract.MaxTreeEntries
	MaxManifest   = 64 << 10
	MaxWire       = 2 * MaxBytes // Base64 bodies plus bounded path metadata.
	// Disk only: fifty maximal saved runs plus bounded live-write headroom;
	// source-delivery concurrency is independent.
	GlobalBytes    = 2200 << 20
	WorkBytes      = 72 << 20
	MemoryBytes    = 5*(WorkBytes+3*MaxBytes+MaxPatchBytes) + 6<<20
	ManifestHeader = "Oberth-Assist-Manifest"
	ManifestFile   = "assist-manifest.json"
	// HoldDeadlineFile and HoldStartFile carry authenticated native Pod timing.
	HoldDeadlineFile  = "native-deadline"
	HoldStartFile     = "native-start"
	UnavailableReason = "assist source unavailable"
	UnavailableRemedy = "Ask an administrator to check this run's assist source delivery warning."
)

type Stamp struct {
	Digest  string `json:"digest"`
	Size    int64  `json:"size"`
	Exec    bool   `json:"exec"`
	Special bool   `json:"special,omitempty"`
}
type File struct {
	Data    []byte `json:"data,omitempty"`
	Exec    bool   `json:"exec,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
}
type Change struct {
	Before Stamp `json:"before"`
	File   File  `json:"file"`
}
type Capture struct {
	Changes   map[string]Change `json:"changes"`
	Delivered map[string]Stamp  `json:"delivered"`
}

// ExportPart is server-owned provenance for one step's contribution. It never
// enters helper manifests. Files are bounded optional export snapshots.
type ExportPart struct {
	Files         map[string]File
	CheckedDigest string
	Reason        string
}

type Recovery struct {
	ExportParts map[string]ExportPart `json:"ExportParts,omitempty"`
	// CheckedDigest is written only by the server after checking the whole patch.
	CheckedDigest string `json:"CheckedDigest,omitempty"`
	Manifest      Manifest
	Files         map[string]File
	// SealedFormats retains canonical encodings after full checkpoints are pruned.
	SealedFormats map[string]PatchFormat `json:"SealedFormats,omitempty"`
}

func (r Recovery) Valid() bool {
	if len(r.Files) != len(r.Manifest.Files) || len(r.Files) > MaxFiles {
		return false
	}
	total := 0
	for p, f := range r.Files {
		stamp, exists := r.Manifest.Files[p]
		if !exists || !validPath(p) || len(f.Data) > MaxFile || !text(f.Data) || f.Deleted && (len(f.Data) != 0 || f.Exec) || f.Stamp() != stamp {
			return false
		}
		total += len(f.Data)
	}
	return total <= MaxBytes
}

// Manifest lives beside the helper socket, outside /work/src. It contains no file bodies.
type Manifest struct {
	Run, Commit, NativeUID, PodUID string
	Version                        int64
	Chain, Patch                   string
	Files                          map[string]Stamp
	Ignores                        map[string][]byte
	IgnoredTracked                 []string
	Tracked                        []string
	PatchFormat                    PatchFormat `json:"PatchFormat,omitempty"`
}

func (f File) Stamp() Stamp {
	if f.Deleted {
		return Stamp{}
	}
	return Stamp{Digest: sourcecontract.Digest(f.Data), Size: int64(len(f.Data)), Exec: f.Exec}
}
func EmptyChain() string { return sourcecontract.Digest(nil) }

const (
	CapacityReason = "assist memory busy; retry resume"
	CapacityRemedy = "Wait for other assist operations to finish, then retry resume; ask an administrator if capacity stays busy."
	CaptureReason  = "assist capture manifest unavailable"
	CaptureRemedy  = "Revert workspace edits to resume without a patch, or ask an administrator to check source delivery."
)

func CaptureUnavailable() error {
	e := publicerr.New(publicerr.InvalidTransition, CaptureReason, CaptureRemedy, nil)
	e.ID = "assist_capture_unavailable"
	return e
}

func Refuse(reason string) error {
	if reason == CapacityReason {
		e := publicerr.New(publicerr.InvalidTransition, reason, CapacityRemedy, nil)
		e.ID = "assist_patch_capacity"
		return e
	}
	remedy := "Push your reviewed patch for a fresh run."
	if reason == "patch includes binary files" {
		remedy = "Revert the binary change before release."
	}
	e := publicerr.New(publicerr.InvalidTransition, reason, remedy, nil)
	e.ID = "assist_patch"
	return e
}
func Unavailable(cause ...error) error {
	e := publicerr.New(publicerr.InvalidTransition, UnavailableReason, UnavailableRemedy, errors.Join(cause...))
	e.ID = "assist_patch"
	return e
}
func validPath(p string) bool {
	return sourcecontract.ValidateFilePath(p) == nil && !strings.ContainsAny(p, "\\\x00\r\n") && p != ".git" && !strings.HasPrefix(p, ".git/")
}
func Paths[V any](m map[string]V) []string {
	p := make([]string, 0, len(m))
	for k := range m {
		p = append(p, k)
	}
	sort.Strings(p)
	return p
}
func (m Manifest) Encode() ([]byte, error) {
	b, err := json.Marshal(m)
	if err != nil || len(b) > MaxManifest {
		return nil, Refuse("assist manifest too large")
	}
	return b, nil
}
func DecodeManifest(b []byte) (Manifest, error) {
	var m Manifest
	if len(b) > MaxManifest || json.Unmarshal(b, &m) != nil || len(m.Files) > MaxFiles || m.Run == "" || m.Commit == "" || m.NativeUID == "" || m.PodUID == "" {
		return m, Unavailable()
	}
	for p, s := range m.Files {
		if !validManifestFile(p, s) {
			return m, Unavailable()
		}
	}

	return m, nil
}
func foldChain(before string, seq int64, patch string) string {
	return sourcecontract.Digest(fmt.Appendf(nil, "%s:%d:%s", before, seq, patch))
}

func validManifestFile(p string, s Stamp) bool {
	if !validPath(p) || s.Special || s.Size < 0 || s.Size > MaxFile {
		return false
	}
	return s.Digest == "" || len(s.Digest) == 64
}
