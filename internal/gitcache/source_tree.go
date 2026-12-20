package gitcache

import (
	"bytes"
	"context"

	"github.com/oberthci/oberth/internal/boundedio"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

// SourceTree reads C's entry modes from the server's immutable objects. Main
// checkout archives omit unsupported entries, so they cannot prove absence at C.
func (c *Cache) SourceTree(ctx context.Context, r sourcecontract.Revision) (map[string]int64, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	p, err := c.path(r.Repository)
	if err != nil {
		return nil, err
	}
	if err = c.lockRead(ctx, p); err != nil {
		return nil, err
	}
	defer c.unlock(p)
	if err = c.commit(ctx, p, r.Commit); err != nil {
		return nil, err
	}
	data := boundedio.New(8 << 20)
	if err = c.run(ctx, command{dir: p, args: []string{"ls-tree", "-r", "-l", "-z", r.Commit}, output: data}); err != nil {
		return nil, err
	}
	if err = data.Err(); err != nil {
		return nil, err
	}
	return sourceTreeModes(data.Bytes())
}

func sourceTreeModes(data []byte) (map[string]int64, error) {
	tree := map[string]int64{}
	for len(data) > 0 {
		record, rest, ok := bytes.Cut(data, []byte{0})
		if !ok {
			return nil, refuse("tree metadata")
		}
		entry, err := parseEntry(record)
		if err != nil {
			return nil, err
		}
		tree[entry.path] = entry.mode
		if len(tree) > sourcecontract.MaxTreeEntries {
			return nil, refuse("tree inventory")
		}
		data = rest
	}
	return tree, nil
}

// SourceChanges names the changed leaves of two immutable commits. The archive
// reader separately validates their types, modes and bounded blob contents.
func (c *Cache) SourceChanges(ctx context.Context, base sourcecontract.Revision, fix string, maxPaths int) (map[string]bool, error) {
	if err := base.Validate(); err != nil {
		return nil, err
	}
	if err := (sourcecontract.Revision{Repository: base.Repository, Commit: fix}).Validate(); err != nil {
		return nil, err
	}
	p, err := c.path(base.Repository)
	if err != nil {
		return nil, err
	}
	if err = c.lockRead(ctx, p); err != nil {
		return nil, err
	}
	defer c.unlock(p)
	out := boundedio.New(2 << 20)
	err = c.run(ctx, command{dir: p, args: []string{"diff-tree", "-r", "--no-renames", "--no-commit-id", "--name-only", "-z", base.Commit, fix, "--"}, output: out})
	if err != nil {
		return nil, err
	}
	return changedSourcePaths(out, maxPaths)
}

func changedSourcePaths(out *boundedio.Buffer, maxPaths int) (map[string]bool, error) {
	if err := out.Err(); err != nil {
		return nil, &LimitError{Limit: 2 << 20, Unit: "bytes"}
	}
	paths := map[string]bool{}
	for data := out.Bytes(); len(data) > 0; {
		path, rest, ok := bytes.Cut(data, []byte{0})
		if !ok || len(path) == 0 {
			return nil, refuse("tree metadata")
		}
		paths[string(path)] = true
		if len(paths) > maxPaths {
			return nil, &LimitError{Limit: int64(maxPaths), Unit: "files"}
		}
		data = rest
	}
	return paths, nil
}
