package assistpatch

import (
	"bytes"
	"context"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"maps"
	"path"
	"sync"

	gitignore "github.com/monochromegane/go-gitignore"
	"github.com/oberthci/oberth/internal/model"
)

type State struct {
	ExportParts    map[string]ExportPart
	CheckedDigest  string
	Overlay, Base  map[string]File
	Patch          []byte
	PatchFormat    PatchFormat
	SealedFormats  map[string]PatchFormat
	Metadata       model.AssistPatch
	Chain          string
	Ignores        map[string][]byte
	IgnoredTracked []string
	Tracked        []string
	PolicyChecked  bool
	PolicyErr      error
}

func Empty() State {
	return State{Overlay: map[string]File{}, Base: map[string]File{}, Chain: EmptyChain()}
}
func (s State) Manifest(run, commit, native, pod string) Manifest {
	m := Manifest{Run: run, Commit: commit, NativeUID: native, PodUID: pod, Version: s.Metadata.Version, Chain: s.Chain, Patch: s.Metadata.Digest, Files: map[string]Stamp{}, Ignores: s.Ignores, IgnoredTracked: s.IgnoredTracked, Tracked: s.Tracked, PatchFormat: s.PatchFormat}
	for p, f := range s.Overlay {
		m.Files[p] = f.Stamp()
	}
	return m
}
func (s State) Size() int {
	n := len(s.Patch) + 4096
	for step, part := range s.ExportParts {
		n += len(step) + len(part.Reason) + len(part.CheckedDigest) + 128
		for path, file := range part.Files {
			n += len(path) + len(file.Data) + 128
		}
	}
	for chain := range s.SealedFormats {
		n += len(chain) + 128
	}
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
	out, err := s.foldFiles(c, Base{Files: base, Ignores: ignores})
	if err != nil {
		return State{}, err
	}
	format := PatchFormatUnified
	if s.PatchFormat == PatchFormatUnifiedSHA256 {
		format = s.PatchFormat
	}
	if s.Metadata.State == "sealed" && s.PatchFormat != format && maps.EqualFunc(s.Overlay, out.Overlay, func(a, b File) bool { return a.Stamp() == b.Stamp() }) {
		// A no-op preview or repeated fix must retain the already-sealed identity.
		format = s.PatchFormat
	}
	return out.sealPatch(s.Chain, seq, format)
}

// FoldForFormat verifies a sealed capture using that checkpoint's canonical bytes.
func (s State) FoldForFormat(seq int64, c Capture, base Base, format PatchFormat) (State, error) {
	out, err := s.foldFiles(c, base)
	if err != nil {
		return State{}, err
	}
	return out.sealPatch(s.Chain, seq, format)
}

// CommitFiles holds the changed paths of one commit and their content in it.
type CommitFiles struct {
	Commit string
	Files  map[string]File
	Paths  map[string]bool
}

// Replace seals the complete base-to-commit delta, dropping earlier workspace edits
// while retaining the current checkpoint as the predecessor.
func (s State) Replace(seq int64, base Base, fix CommitFiles) (State, error) {
	out := Empty()
	out.Ignores, out.IgnoredTracked, out.Tracked = base.Ignores, base.IgnoredTracked, base.Tracked
	for _, p := range Paths(fix.Paths) {
		a, old := base.Files[p]
		b, added := fix.Files[p]
		if err := submittedPath(p); err != nil {
			return State{}, err
		}
		if !old && !added {
			return State{}, Refuse("patch path unsupported")
		}
		a.Deleted, b.Deleted = !old, !added
		if a.Stamp() == b.Stamp() {
			return State{}, Refuse("patch does not match source")
		}
		out.Base[p], out.Overlay[p] = a, b
	}
	if err := out.checkBounds(); err != nil {
		return State{}, err
	}
	out.SealedFormats = s.SealedFormats
	if s.Metadata.State == "sealed" {
		out.SealedFormats = recordFormat(s.SealedFormats, s.Chain, s.PatchFormat)
	}
	format := PatchFormatUnified
	if len(fix.Commit) == 64 {
		format = PatchFormatUnifiedSHA256
	}
	return out.sealPatch(s.Chain, seq, format)
}

func (s State) foldFiles(c Capture, base Base) (State, error) {
	out := Empty()
	out.ExportParts = s.ExportParts
	out.SealedFormats = s.SealedFormats
	if s.Metadata.State == "sealed" {
		out.SealedFormats = recordFormat(s.SealedFormats, s.Chain, s.PatchFormat)
	}
	out.Ignores = base.Ignores
	out.IgnoredTracked = s.IgnoredTracked
	out.Tracked = s.Tracked
	for p, f := range s.Overlay {
		out.Overlay[p] = f
	}
	for p, f := range s.Base {
		out.Base[p] = f
	}
	for p, change := range c.Changes {
		if err := out.foldPath(p, change, foldInput{base: base.Files, delivered: c.Delivered}); err != nil {
			return State{}, err
		}
	}
	if err := out.checkBounds(); err != nil {
		return State{}, err
	}
	return out, nil
}

func (s State) sealPatch(before string, seq int64, format PatchFormat) (State, error) {
	patch, err := DiffForFormat(s.Base, s.Overlay, format)
	if err != nil {
		return State{}, err
	}
	s.Patch, s.PatchFormat = patch, format
	s.Metadata = model.AssistPatch{Version: seq, State: "sealed", Digest: sourcecontract.Digest(patch), Size: int64(len(patch)), Files: Paths(s.Overlay)}
	s.Chain = foldChain(before, seq, s.Metadata.Digest)
	return s, nil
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
	// A stale sibling may repeat an accepted edit, but cannot overwrite it.
	if change.Before != latest.Stamp() {
		if alreadyAccepted(original, latest, change) {
			return nil
		}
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
	paths := Paths(s.Overlay)
	if len(paths) > MaxFiles {
		return countBounds(paths[MaxFiles], len(paths))
	}
	total, old := 0, 0
	for _, p := range paths {
		f := s.Overlay[p]
		total += len(f.Data)
		if err := fileBounds(p, int64(len(f.Data))); err != nil {
			return err
		}
		if err := totalBounds(p, total); err != nil {
			return err
		}
	}
	for _, p := range Paths(s.Base) {
		f := s.Base[p]
		old += len(f.Data)
		if err := fileBounds(p, int64(len(f.Data))); err != nil {
			return err
		}
		if err := totalBounds(p, old); err != nil {
			return err
		}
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
	gate      chan struct{}
	state     State
	present   bool
	charge    int
	users     int
	transient bool
}

// Memory owns all run maps and patch buffers. Work reservations include candidate,
// base and encoded transfer buffers; fresh deliveries use only the run gate.
type Memory struct {
	mu     sync.Mutex
	runs   map[string]*slot
	used   int
	cached int // Sum of retained run-slot charges.
}

func NewMemory() *Memory { return &Memory{runs: map[string]*slot{}} }
func (m *Memory) With(ctx context.Context, id string, fn func(*State, bool) error) error {
	return m.with(ctx, id, WorkBytes, fn)
}

// Delivery shares the sealing/collection gate and caches the run's source policy
// without reserving candidate, base or patch transfer buffers.
func (m *Memory) Delivery(ctx context.Context, id string, fn func(*State, bool) error) error {
	return m.with(ctx, id, 0, fn)
}

func (m *Memory) with(ctx context.Context, id string, reservation int, fn func(*State, bool) error) error {
	s, err := m.acquire(id, reservation)
	if err != nil {
		return err
	}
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
	if reservation > 0 && (s.transient || m.used+reservation > MemoryBytes) {
		m.mu.Unlock()
		return Refuse(CapacityReason)
	}
	m.used += reservation
	m.mu.Unlock()
	current := s.state
	if !s.present {
		current = Empty()
	}
	err = fn(&current, s.present)
	m.mu.Lock()
	m.used -= reservation
	if err == nil && !s.transient {
		m.commit(s, current, reservation)
	}
	m.mu.Unlock()
	return err
}

func (m *Memory) acquire(id string, reservation int) (*slot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.runs[id]
	if s == nil {
		full := len(m.runs) >= 256
		if full && reservation > 0 {
			return nil, Refuse(CapacityReason)
		}
		s = &slot{gate: make(chan struct{}, 1), transient: full}
		if full {
			// Fresh source still gets the sealing gate when the cache is full.
			// Skip optional policy rather than unpacking it on every delivery.
			s.state, s.present = Empty(), true
			s.state.PolicyChecked, s.state.PolicyErr = true, Refuse(CapacityReason)
		}
		m.runs[id] = s
	}
	s.users++
	return s, nil
}

// Called with mu held. Optional policy leaves room for one more patch-work
// reservation. Transient pressure discards this cache attempt, not future ones.
func (m *Memory) commit(s *slot, current State, reservation int) {
	charge := current.Size()
	if reservation == 0 && (m.cached-s.charge+charge+WorkBytes > MemoryBytes || m.used-s.charge+charge > MemoryBytes) {
		return
	}
	m.cached += charge - s.charge
	m.used += charge - s.charge
	s.state, s.present, s.charge = current, true, charge
}

func (m *Memory) releaseSlot(id string, s *slot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.users--
	if s.users == 0 && (!s.present || s.transient) && m.runs[id] == s {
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
		m.cached -= s.charge
		delete(m.runs, id)
	}
	m.mu.Unlock()
}

func (m *Memory) Pin(s State) (func(), error) {
	n := s.Size()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.used+n > MemoryBytes {
		return nil, Refuse(CapacityReason)
	}
	m.used += n
	var once sync.Once
	return func() { once.Do(func() { m.mu.Lock(); m.used -= n; m.mu.Unlock() }) }, nil
}
