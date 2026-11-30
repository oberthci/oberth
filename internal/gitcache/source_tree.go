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
