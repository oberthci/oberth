package assistpatch

import (
	"bytes"
	"slices"
)

const (
	maxContainmentEdits = 256
	maxContainmentWork  = 4 << 20
)

func alreadyAccepted(original, latest File, change Change) bool {
	if change.File.Stamp() == latest.Stamp() {
		return true
	}
	// A delivered stamp alone cannot supply an older file's preimage bytes.
	if change.Before != original.Stamp() {
		return false
	}
	for _, f := range []File{original, latest, change.File} {
		if f.Deleted || len(f.Data) > MaxFile {
			return false
		}
	}
	if change.File.Exec != original.Exec && change.File.Exec != latest.Exec {
		return false
	}
	if bytes.Equal(change.File.Data, original.Data) || bytes.Equal(change.File.Data, latest.Data) {
		return true
	}
	return containedLines(original.Data, latest.Data, change.File.Data)
}

func containedLines(original, latest, changed []byte) bool {
	base, accepted, candidate := splitPatchLines(original), splitPatchLines(latest), splitPatchLines(changed)
	edits, ok := lineEdits(base, accepted)
	if !ok {
		return false
	}
	c := lineComparison{after: candidate, work: comparisonWork(max(len(original), len(latest), len(changed)))}
	states, from := []int{0}, 0
	for _, h := range edits {
		states = c.advance(states, base, from, h.beforeStart)
		kept := c.advance(states, base, h.beforeStart, h.beforeEnd)
		applied := c.advance(states, accepted, h.afterStart, h.afterEnd)
		states = append(kept, applied...)
		slices.Sort(states)
		states = slices.Compact(states)
		if len(states) == 0 || c.work < 0 {
			return false
		}
		from = h.beforeEnd
	}
	states = c.advance(states, base, from, base.count())
	return c.work >= 0 && slices.Contains(states, candidate.count())
}

// Each reachable candidate offset either keeps or applies an accepted line edit.
func (c *lineComparison) advance(states []int, source patchLines, start, end int) []int {
	next := make([]int, 0, len(states))
	for _, at := range states {
		if at+end-start > c.after.count() {
			continue
		}
		c.work -= max(1, end-start)
		if c.work < 0 {
			return nil
		}
		if bytes.Equal(source.span(start, end), c.after.span(at, at+end-start)) {
			next = append(next, at+end-start)
		}
	}
	return next
}

// Line offsets retain exact newline bytes without allocating a string per line.
type patchLines struct {
	data    []byte
	offsets []uint32
}

func splitPatchLines(data []byte) patchLines {
	offsets := make([]uint32, 1, bytes.Count(data, []byte{'\n'})+2)
	for i, b := range data {
		if b == '\n' {
			offsets = append(offsets, uint32(i+1))
		}
	}
	if offsets[len(offsets)-1] != uint32(len(data)) {
		offsets = append(offsets, uint32(len(data)))
	}
	return patchLines{data: data, offsets: offsets}
}

func (s patchLines) slice(start, end int) patchLines {
	return patchLines{data: s.data, offsets: s.offsets[start : end+1]}
}

func (s patchLines) count() int { return len(s.offsets) - 1 }
func (s patchLines) span(start, end int) []byte {
	return s.data[s.offsets[start]:s.offsets[end]]
}

type lineEdit struct {
	beforeStart, beforeEnd int
	afterStart, afterEnd   int
}

func (h lineEdit) shift() int {
	return max(h.beforeStart-h.afterStart, h.afterStart-h.beforeStart)
}

type lineComparison struct {
	before, after patchLines
	work          int
	substitutions bool
}

// Track the furthest reachable line per diagonal, with bounded edits and work.
func lineEdits(before, after patchLines) ([]lineEdit, bool) {
	return compareLines(before, after, true)
}

func compareLines(before, after patchLines, substitutions bool) ([]lineEdit, bool) {
	c := lineComparison{before: before, after: after, work: comparisonWork(max(len(before.data), len(after.data))), substitutions: substitutions}
	return c.edits()
}

// Keep the canonical work floor; larger permitted files scale within their byte bound.
func comparisonWork(size int) int { return max(maxContainmentWork, 4*size) }

func (c lineComparison) edits() ([]lineEdit, bool) {
	v := emptyDiagonals()
	trace := make([][]int, 0, maxContainmentEdits+1)
	for d := 0; d <= maxContainmentEdits; d++ {
		next := emptyDiagonals()
		trace = append(trace, next)
		for k := -d; k <= d; k++ {
			h := lineEdit{}
			if d > 0 {
				var ok bool
				h, ok = c.pick(v, k)
				if !ok {
					continue
				}
			}
			x, y, ok := c.match(h.beforeEnd, h.afterEnd)
			if !ok {
				return nil, false
			}
			next[maxContainmentEdits+1+k] = x
			if x == c.before.count() && y == c.after.count() {
				return c.traceEdits(trace, x, y), true
			}
		}
		v = next
	}
	return nil, false
}

func emptyDiagonals() []int {
	v := make([]int, 2*maxContainmentEdits+3)
	for i := range v {
		v[i] = -1
	}
	return v
}

func (c lineComparison) pick(v []int, k int) (lineEdit, bool) {
	r, d, i := v[maxContainmentEdits+1+k], v[maxContainmentEdits+k], v[maxContainmentEdits+k+2]
	// On ties keep earlier edits closest to their original source positions.
	choices := []lineEdit{{r, r + 1, r - k, r - k + 1}, {d, d + 1, d - k + 1, d - k + 1}, {i, i, i - k - 1, i - k}}
	if !c.substitutions {
		choices = choices[1:]
	}
	best := lineEdit{beforeEnd: -1}
	for _, h := range choices {
		if h.beforeStart < 0 || h.afterStart < 0 || h.beforeEnd > c.before.count() || h.afterEnd > c.after.count() {
			continue
		}
		if h.beforeEnd > best.beforeEnd || h.beforeEnd == best.beforeEnd && h.shift() < best.shift() {
			best = h
		}
	}
	return best, best.beforeEnd >= 0
}

func (c *lineComparison) match(x, y int) (int, int, bool) {
	for x < c.before.count() && y < c.after.count() {
		c.work--
		if c.work < 0 {
			return x, y, false
		}
		if !bytes.Equal(c.before.span(x, x+1), c.after.span(y, y+1)) {
			break
		}
		x++
		y++
	}
	return x, y, true
}

func (c lineComparison) traceEdits(trace [][]int, x, y int) []lineEdit {
	edits := make([]lineEdit, 0, len(trace)-1)
	for d := len(trace) - 1; d > 0; d-- {
		h, _ := c.pick(trace[d-1], x-y)
		edits = append(edits, h)
		x, y = h.beforeStart, h.afterStart
	}
	slices.Reverse(edits)
	return edits
}
