package assistpatch

import "bytes"

// Count the complete file's diff while retaining at most the export ceiling.
type patchBuffer struct {
	bytes.Buffer
	size int
}

func (b *patchBuffer) Write(p []byte) (int, error) {
	b.size += len(p)
	_, _ = b.Buffer.Write(p[:min(len(p), MaxPatchBytes-b.Len())])
	return len(p), nil
}

func (b *patchBuffer) WriteString(s string) (int, error) {
	b.size += len(s)
	_, _ = b.Buffer.WriteString(s[:min(len(s), MaxPatchBytes-b.Len())])
	return len(s), nil
}

func (b *patchBuffer) WriteByte(c byte) error {
	b.size++
	if b.Len() < MaxPatchBytes {
		return b.Buffer.WriteByte(c)
	}
	return nil
}
