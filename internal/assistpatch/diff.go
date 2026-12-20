package assistpatch

import (
	"bytes"
	"fmt"
	"strings"
)

// PatchFormat identifies the canonical bytes bound by a sealed checkpoint.
// Zero is the released whole-file encoding. Changed emitter bytes need a new value.
type PatchFormat uint8

const (
	PatchFormatWhole PatchFormat = iota
	PatchFormatUnified
	PatchFormatUnifiedSHA256
)

// Diff emits bounded text hunks and Git binary literals, without Git.
func Diff(base, overlay map[string]File) ([]byte, error) {
	return PatchFormatUnified.diff(base, overlay)
}

// DiffForFormat reconstructs the exact recorded encoding before checking its digest.
func DiffForFormat(base, overlay map[string]File, format PatchFormat) ([]byte, error) {
	switch format {
	case PatchFormatUnified:
		return Diff(base, overlay)
	case PatchFormatWhole, PatchFormatUnifiedSHA256:
		return format.diff(base, overlay)
	default:
		return nil, Unavailable()
	}
}

func (format PatchFormat) diff(base, overlay map[string]File) ([]byte, error) {
	var out patchBuffer
	for _, p := range Paths(overlay) {
		a, ok := base[p]
		if !ok {
			a = File{Deleted: true}
		}
		b := overlay[p]
		if a.Stamp() == b.Stamp() {
			continue
		}
		if err := fileBounds(p, int64(max(len(a.Data), len(b.Data)))); err != nil {
			return nil, err
		}
		format.diffFile(&out, p, a, b)
		if out.size > MaxPatchBytes {
			return nil, boundRefusal("patch exceeds byte bound", p, int64(out.size), MaxPatchBytes)
		}
	}
	return out.Bytes(), nil
}
func (format PatchFormat) diffFile(out *patchBuffer, p string, a, b File) {
	fmt.Fprintf(out, "diff --git %s %s\n", quote("a/"+p), quote("b/"+p))
	switch {
	case a.Deleted:
		fmt.Fprintf(out, "new file mode %s\n", mode(b))
	case b.Deleted:
		fmt.Fprintf(out, "deleted file mode %s\n", mode(a))
	case a.Exec != b.Exec:
		fmt.Fprintf(out, "old mode %s\nnew mode %s\n", mode(a), mode(b))
	}
	if binaryChange(a, b) {
		binaryDiff(out, a, b, format == PatchFormatUnifiedSHA256)
		return
	}
	if !bytes.Equal(a.Data, b.Data) {
		ap, bp := quote("a/"+p), quote("b/"+p)
		if a.Deleted {
			ap = "/dev/null"
		}
		if b.Deleted {
			bp = "/dev/null"
		}
		fmt.Fprintf(out, "--- %s\n+++ %s\n", ap, bp)
		if format == PatchFormatWhole {
			wholeFileHunks(out, splitPatchLines(a.Data), splitPatchLines(b.Data))
		} else {
			diffHunks(out, splitPatchLines(a.Data), splitPatchLines(b.Data))
		}
	}
}

func wholeFileHunks(out *patchBuffer, a, b patchLines) {
	fmt.Fprintf(out, "@@ -%s +%s @@\n", wholeFileRange(a.count()), wholeFileRange(b.count()))
	lines(out, '-', a.data)
	lines(out, '+', b.data)
}

func wholeFileRange(count int) string {
	if count == 0 {
		return "0,0"
	}
	return fmt.Sprintf("1,%d", count)
}

func diffHunks(out *patchBuffer, a, b patchLines) {
	const context = 3
	edits := diffEdits(a, b)
	for i := 0; i < len(edits); {
		first, end := edits[i], i+1
		for end < len(edits) && edits[end].beforeStart-edits[end-1].beforeEnd <= 2*context {
			end++
		}
		last := edits[end-1]
		leading := min(context, first.beforeStart, first.afterStart)
		trailing := min(context, a.count()-last.beforeEnd, b.count()-last.afterEnd)
		startA, startB := first.beforeStart-leading, first.afterStart-leading
		endA, endB := last.beforeEnd+trailing, last.afterEnd+trailing
		fmt.Fprintf(out, "@@ -%s +%s @@\n", lineRange(startA, endA), lineRange(startB, endB))
		at := startA
		for _, h := range edits[i:end] {
			lines(out, ' ', a.span(at, h.beforeStart))
			lines(out, '-', a.span(h.beforeStart, h.beforeEnd))
			lines(out, '+', b.span(h.afterStart, h.afterEnd))
			at = h.beforeEnd
		}
		lines(out, ' ', a.span(at, endA))
		i = end
	}
}

func diffEdits(a, b patchLines) []lineEdit {
	start, endA, endB := 0, a.count(), b.count()
	for start < endA && start < endB && bytes.Equal(a.span(start, start+1), b.span(start, start+1)) {
		start++
	}
	for endA > start && endB > start && bytes.Equal(a.span(endA-1, endA), b.span(endB-1, endB)) {
		endA--
		endB--
	}
	// Export counts added/deleted lines; containment also permits substitutions.
	edits, ok := compareLines(a.slice(start, endA), b.slice(start, endB), false)
	if !ok {
		// High-churn files retain a bounded replacement of only the unmatched span.
		return []lineEdit{{start, endA, start, endB}}
	}
	for i := range edits {
		edits[i].beforeStart += start
		edits[i].beforeEnd += start
		edits[i].afterStart += start
		edits[i].afterEnd += start
	}
	return joinLineEdits(edits)
}

func joinLineEdits(edits []lineEdit) []lineEdit {
	joined := edits[:0]
	for _, h := range edits {
		if len(joined) > 0 {
			last := &joined[len(joined)-1]
			if last.beforeEnd == h.beforeStart && last.afterEnd == h.afterStart {
				last.beforeEnd, last.afterEnd = h.beforeEnd, h.afterEnd
				continue
			}
		}
		joined = append(joined, h)
	}
	return joined
}

func mode(f File) string {
	if f.Exec {
		return "100755"
	}
	return "100644"
}
func lineRange(start, end int) string {
	if start == end {
		return fmt.Sprintf("%d,0", start)
	}
	if end-start == 1 {
		return fmt.Sprint(start + 1)
	}
	return fmt.Sprintf("%d,%d", start+1, end-start)
}
func lines(out *patchBuffer, sign byte, b []byte) {
	for len(b) > 0 {
		line, rest, ok := bytes.Cut(b, []byte{'\n'})
		_ = out.WriteByte(sign)
		_, _ = out.Write(line)
		_ = out.WriteByte('\n')
		if !ok {
			_, _ = out.WriteString("\\ No newline at end of file\n")
		}
		b = rest
	}
}
func quote(p string) string {
	if !strings.ContainsAny(p, "\"\\ \t\r\n") && ascii(p) {
		return p
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range []byte(p) {
		if c == '"' || c == '\\' {
			b.WriteByte('\\')
			b.WriteByte(c)
		} else if c < 32 || c >= 127 {
			fmt.Fprintf(&b, "\\%03o", c)
		} else {
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
func ascii(p string) bool {
	for _, c := range []byte(p) {
		if c < 32 || c >= 127 {
			return false
		}
	}
	return true
}
