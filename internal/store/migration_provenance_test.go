package store

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func (f migrationFixture) verifySource(ctx context.Context) error {
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(f.SourceTree) {
		return fmt.Errorf("schema %d fixture source tree is invalid", f.Schema)
	}
	kind, err := exec.CommandContext(ctx, "git", "--no-replace-objects", "cat-file", "-t", f.SourceTree).Output()
	if err != nil {
		return fmt.Errorf("resolve schema %d fixture source tree %s: %w", f.Schema, f.SourceTree, err)
	}
	if string(kind) != "tree\n" {
		return fmt.Errorf("schema %d fixture source must be a tree", f.Schema)
	}
	body, err := exec.CommandContext(ctx, "git", "--no-replace-objects", "cat-file", "blob", f.SourceTree+":internal/store/schema.go").Output()
	if err != nil {
		return fmt.Errorf("read schema %d fixture source: %w", f.Schema, err)
	}
	declaration := regexp.MustCompile(fmt.Sprintf(`(?m)^const Schema = %d$`, f.Schema))
	if !declaration.Match(body) {
		return fmt.Errorf("fixture source does not declare schema %d", f.Schema)
	}
	return nil
}

// Check every recorded source, including fixtures outside the live step range.
func verifyFixtureSources(ctx context.Context, directory string) error {
	paths, err := filepath.Glob(filepath.Join(directory, "schema*"))
	if err != nil {
		return err
	}
	var stems []string
	for _, path := range paths {
		name := filepath.Base(path)
		for _, suffix := range []string{".json", ".sqlite.gz"} {
			if strings.HasSuffix(name, suffix) {
				stems = append(stems, strings.TrimSuffix(name, suffix))
			}
		}
	}
	slices.Sort(stems)
	if len(stems) == 0 {
		return fmt.Errorf("no fixture provenance in %s", directory)
	}
	for _, stem := range slices.Compact(stems) {
		_, fixture, err := readFixture(directory, stem)
		if err != nil {
			return fmt.Errorf("read fixture %s: %w", stem, err)
		}
		if err := fixture.verifySource(ctx); err != nil {
			return fmt.Errorf("verify fixture %s: %w", stem, err)
		}
	}
	return nil
}

func TestMigrationFixtureSourceDeclaresRecordedSchema(t *testing.T) {
	body, fixture, err := readMigrationFixture("testdata/migrations", 6)
	requireOK(t, err)
	requireOK(t, fixture.verifySource(t.Context()))
	wrongSchema := fixture
	wrongSchema.Schema++
	if wrongSchema.verifySource(t.Context()) == nil {
		t.Fatal("fixture source schema mismatch was accepted")
	}
	wrongTree := fixture
	wrongTree.SourceTree = strings.Repeat("0", 40)
	if wrongTree.verifySource(t.Context()) == nil {
		t.Fatal("missing fixture source tree was accepted")
	}
	fixture.SourceTree = strings.Repeat("x", 40)
	if fixture.validate(6, body) == nil {
		t.Fatal("non-hex fixture tree was accepted")
	}
}
