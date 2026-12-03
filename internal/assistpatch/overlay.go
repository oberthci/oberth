package assistpatch

import (
	"bytes"
	"context"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"path"
	"sync"

	gitignore "github.com/monochromegane/go-gitignore"
	"github.com/oberthci/oberth/internal/model"
)

type State struct {
	Overlay, Base  map[string]File
	Patch          []byte
	Metadata       model.AssistPatch
	Chain          string
	Ignores        map[string][]byte
	IgnoredTracked []string
	Tracked        []string
}

func Empty() State {
	return State{Overlay: map[string]File{}, Base: map[string]File{}, Chain: EmptyChain()}
}
func (s State) Manifest(run, commit, native, pod string) Manifest {
	m := Manifest{Run: run, Commit: commit, NativeUID: native, PodUID: pod, Version: s.Metadata.Version, Chain: s.Chain, Patch: s.Metadata.Digest, Files: map[string]Stamp{}, Ignores: s.Ignores, IgnoredTracked: s.IgnoredTracked, Tracked: s.Tracked}
	for p, f := range s.Overlay {
		m.Files[p] = f.Stamp()
	}
	return m
}
func (s State) Size() int {
	n := len(s.Patch) + 4096
	for _, paths := range [][]string{s.IgnoredTracked, s.Tracked} {
		for _, p := range paths {
			n += len(p) + 16
		}
	}
	for p, b := range s.Ignores {
		n += len(p) + len(b) + 128
	}
	for p, f := range s.Overlay {
		n += len(p) + len(f.Data) + 128
	}
	for p, f := range s.Base {
		n += len(p) + len(f.Data) + 128
	}
	return n
}
func (s State) Fold(seq int64, c Capture, base map[string]File, ignores map[string][]byte) (State, error) {
	out := Empty()
	out.Ignores = ignores
	out.IgnoredTracked = s.IgnoredTracked
	out.Tracked = s.Tracked
	for p, f := range s.Overlay {
		out.Overlay[p] = f
	}
	for p, f := range s.Base {
		out.Base[p] = f
	}
	for p, change := range c.Changes {
		if err := out.foldPath(p, change, foldInput{base: base, delivered: c.Delivered}); err != nil {
			return State{}, err
		}
	}
	if err := out.checkBounds(); err != nil {
		return State{}, err
	}
	patch, err := Diff(out.Base, out.Overlay)
	if err != nil {
		return State{}, err
	}
	out.Patch = patch
	out.Metadata = model.AssistPatch{Version: seq, State: "sealed", Digest: sourcecontract.Digest(patch), Size: int64(len(patch)), Files: Paths(out.Overlay)}
	out.Chain = foldChain(s.Chain, seq, out.Metadata.Digest)
	return out, nil
}

type foldInput struct {
	base      map[string]File
	delivered map[string]Stamp
}

func (s *State) foldPath(p string, change Change, in foldInput) error {
	if !validPath(p) {
		return Refuse("patch path unsupported")
	}
	original, ok := in.base[p]
	if !ok {
		original = File{Deleted: true}
	}
	if original.Deleted && ignored(p, s.Ignores) {
		return nil
	}
	expected := original.Stamp()
	if delivered, ok := in.delivered[p]; ok {
		expected = delivered
	}
	if change.Before != expected {
		return Refuse("patch preimage changed")
	}
	latest := original
	if f, ok := s.Overlay[p]; ok {
		latest = f
	}
	// A sibling's stale delivered preimage cannot overwrite a newer fold.
	if change.Before != latest.Stamp() {
		return Refuse("patch conflicts with earlier fix")
	}
	if change.File.Stamp() == original.Stamp() {
		delete(s.Overlay, p)
		delete(s.Base, p)
	} else {
		s.Overlay[p] = change.File
		s.Base[p] = original
	}
	return nil
}
func (s State) checkBounds() error {
	total, old := 0, 0
	for _, f := range s.Overlay {
		total += len(f.Data)
		if len(f.Data) > MaxFile || !text(f.Data) {
			return Refuse("patch includes binary files")
		}
	}
	for _, f := range s.Base {
		old += len(f.Data)
	}
	if len(s.Overlay) > MaxFiles || total > MaxBytes || old > MaxBytes {
		return Refuse("patch exceeds byte bound")
	}
	return nil
}

type ignoreMatchers map[string]gitignore.IgnoreMatcher

func ignored(p string, rules map[string][]byte) bool {
	return (ignoreMatchers{}).ignored(p, rules)
}
func (m ignoreMatchers) ignored(p string, rules map[string][]byte) bool {
	for dir := path.Dir(p); ; dir = path.Dir(dir) {
		if rule, ok := rules[path.Join(dir, ".gitignore")]; ok && len(rule) > 0 {
			matcher := m[dir]
			if matcher == nil {
				matcher = gitignore.NewGitIgnoreFromReader("/"+dir, bytes.NewReader(rule))
				m[dir] = matcher
			}
			if matchesIgnore(p, dir, matcher) {
				return true
			}
		}
		if dir == "." {
			return false
		}
	}
}
func matchesIgnore(p, dir string, matcher gitignore.IgnoreMatcher) bool {
	if matcher.Match("/"+p, false) {
		return true
	}
	for parent := path.Dir(p); parent != "." && parent != dir; parent = path.Dir(parent) {
		if matcher.Match("/"+parent, true) {
			return true
		}
	}
	return false
}

type slot struct {
	gate    chan struct{}
	state   State
	present bool
	charge  int
	users   int
}

// Memory owns all run maps and patch buffers. Work reservations include candidate,
// base and encoded transfer buffers; ordinary source deliveries never enter it.
type Memory struct {
	mu   sync.Mutex
	runs map[string]*slot
	used int
}

const workBytes = 32 << 20

func NewMemory() *Memory { return &Memory{runs: map[string]*slot{}} }
func (m *Memory) With(ctx context.Context, id string, fn func(*State, bool) error) error {
	m.mu.Lock()
	s := m.runs[id]
	if s == nil {
		if len(m.runs) >= 256 {
			m.mu.Unlock()
			return Refuse("assist memory limit reached")
		}
		s = &slot{gate: make(chan struct{}, 1)}
		m.runs[id] = s
	}
	s.users++
	m.mu.Unlock()
	defer m.releaseSlot(id, s)
	select {
	case s.gate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.gate }()
	m.mu.Lock()
	if m.runs[id] != s {
		m.mu.Unlock()
		return Unavailable()
	}
	if m.used+workBytes > GlobalBytes {
		m.mu.Unlock()
		return Refuse("assist memory limit reached")
	}
	m.used += workBytes
	m.mu.Unlock()
	current := s.state
	if !s.present {
		current = Empty()
	}
	err := fn(&current, s.present)
	m.mu.Lock()
	m.used -= workBytes
	if err == nil {
		m.used -= s.charge
		s.state, s.present = current, true
		s.charge = current.Size()
		m.used += s.charge
	}
	m.mu.Unlock()
	return err
}

func (m *Memory) releaseSlot(id string, s *slot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.users--
	if s.users == 0 && !s.present && m.runs[id] == s {
		delete(m.runs, id)
	}
}

func (m *Memory) Drop(id string) {
	m.mu.Lock()
	s := m.runs[id]
	if s != nil {
		s.users++
	}
	m.mu.Unlock()
	if s == nil {
		return
	}
	defer m.releaseSlot(id, s)
	s.gate <- struct{}{}
	defer func() { <-s.gate }()
	m.mu.Lock()
	if m.runs[id] == s {
		m.used -= s.charge
		delete(m.runs, id)
	}
	m.mu.Unlock()
}

func (m *Memory) Pin(s State) (func(), error) {
	n := s.Size()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.used+n > GlobalBytes {
		return nil, Refuse("assist memory limit reached")
	}
	m.used += n
	var once sync.Once
	return func() { once.Do(func() { m.mu.Lock(); m.used -= n; m.mu.Unlock() }) }, nil
}
