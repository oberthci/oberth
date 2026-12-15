package assistpatch

import (
	"bytes"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"slices"
	"unicode/utf8"
)

const PageBytes = 64 << 10
const SecretReason = "patch holds a run secret"
const SecretRemedy = "Remove the run secret from the workspace and request the patch again."

// Page checks the whole candidate before disclosing metadata or its first byte.
func Page(s State, q ReadRequest, secrets [][]byte) (PageResult, error) {
	if err := checkRead(s, q, secrets); err != nil {
		return PageResult{}, err
	}
	limit := q.Limit
	if limit == 0 {
		limit = PageBytes
	}
	start := int(q.Offset)
	// JSON strings must preserve UTF-8 bytes exactly across page boundaries.
	if start < len(s.Patch) && !utf8.RuneStart(s.Patch[start]) {
		return PageResult{}, Refuse("patch page invalid")
	}
	end := min(len(s.Patch), start+limit)
	for end < len(s.Patch) && !utf8.RuneStart(s.Patch[end]) {
		end--
	}
	if end == start && start < len(s.Patch) {
		return PageResult{}, Refuse("patch page invalid")
	}
	out := PageResult{Metadata: s.Metadata, Patch: string(s.Patch[start:end])}
	out.Metadata.Files = slices.Clone(s.Metadata.Files)
	if end < len(s.Patch) {
		offset := int64(end)
		out.Next = &offset
	}
	return out, nil
}

// ReadRequest binds each byte window to a whole candidate.
type ReadRequest struct {
	Step, Digest string
	Offset       int64
	Limit        int
}
type PageResult struct {
	Metadata model.AssistPatch
	Patch    string
	Next     *int64
}

func checkRead(s State, q ReadRequest, secrets [][]byte) error {
	for _, value := range secrets {
		if len(value) > 0 && (bytes.Contains(s.Patch, value) || binaryContains(s, value)) {
			return publicerr.New(publicerr.InvalidTransition, SecretReason, SecretRemedy, nil)
		}
	}
	if len(s.Patch) > MaxPatchBytes || sourcecontract.Digest(s.Patch) != s.Metadata.Digest || int64(len(s.Patch)) != s.Metadata.Size {
		return Unavailable()
	}
	return checkReadWindow(s, q)
}
func checkReadWindow(s State, q ReadRequest) error {
	if q.Offset < 0 || q.Limit < 0 || q.Limit > PageBytes || q.Offset > int64(len(s.Patch)) || q.Offset > 0 && q.Digest == "" {
		return Refuse("patch page invalid")
	}
	if q.Digest != "" && q.Digest != s.Metadata.Digest {
		return Refuse("patch digest changed")
	}
	return nil
}

// Binary records disclose both complete bodies, including text on either side.
func binaryContains(s State, value []byte) bool {
	for path, after := range s.Overlay {
		before := s.Base[path]
		if binaryChange(before, after) && (bytes.Contains(before.Data, value) || bytes.Contains(after.Data, value)) {
			return true
		}
	}
	return false
}
