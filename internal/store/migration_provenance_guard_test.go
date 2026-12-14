package store

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixtureProvenanceChecksEveryRecordedObject(t *testing.T) {
	for _, change := range []string{"missing-tree", "commit", "blob", "schema", "database", "builder", "missing-metadata", "missing-database", "missing-builder"} {
		t.Run(change, func(t *testing.T) {
			directory := t.TempDir()
			for _, suffix := range []string{".json", ".sqlite.gz", "_build_test.go.txt"} {
				body, err := os.ReadFile("testdata/migrations/schema22" + suffix)
				requireOK(t, err)
				requireOK(t, os.WriteFile(filepath.Join(directory, "schema22"+suffix), body, 0600))
			}
			requireOK(t, verifyFixtureSources(t.Context(), directory))
			// An additional fixture must be checked even when no live step uses it.
			_, fixture, err := readFixture(directory, "schema22")
			requireOK(t, err)
			database, err := os.ReadFile(filepath.Join(directory, "schema22.sqlite.gz"))
			requireOK(t, err)
			switch change {
			case "missing-tree":
				fixture.SourceTree = strings.Repeat("0", 40)
			case "commit":
				fixture.SourceTree = fixtureGitObject(t, "-c", "user.name=fixture", "-c", "user.email=fixture@oberth.ci", "commit-tree", fixture.SourceTree, "-m", "Fixture source")
			case "blob":
				fixture.SourceTree = fixtureGitObject(t, "rev-parse", fixture.SourceTree+":internal/store/schema.go")
			case "schema":
				fixture.Schema++
			case "database":
				fixture.SHA256 = strings.Repeat("0", 64)
			case "builder":
				fixture.BuilderSHA256 = strings.Repeat("0", 64)
			}
			metadata, err := json.Marshal(fixture)
			requireOK(t, err)
			builder, err := os.ReadFile(filepath.Join(directory, "schema22_build_test.go.txt"))
			requireOK(t, err)
			for _, file := range []struct {
				suffix, missing string
				body            []byte
			}{
				{".json", "missing-metadata", metadata},
				{".sqlite.gz", "missing-database", database},
				{"_build_test.go.txt", "missing-builder", builder},
			} {
				if change != file.missing {
					requireOK(t, os.WriteFile(filepath.Join(directory, "schema99"+file.suffix), file.body, 0600))
				}
			}
			if verifyFixtureSources(t.Context(), directory) == nil {
				t.Fatal("invalid additional fixture provenance was accepted", change)
			}
		})
	}
}

func TestFixtureBuilderDigestRefusesChangedSource(t *testing.T) {
	directory := t.TempDir()
	for _, suffix := range []string{".json", ".sqlite.gz", "_build_test.go.txt"} {
		body, err := os.ReadFile("testdata/migrations/schema22" + suffix)
		requireOK(t, err)
		if suffix == "_build_test.go.txt" {
			body = append(body, '\n')
		}
		requireOK(t, os.WriteFile(filepath.Join(directory, "schema22"+suffix), body, 0600))
	}
	_, _, err := readFixture(directory, "schema22")
	if err == nil || !strings.Contains(err.Error(), "builder digest differs") {
		t.Fatal("modified fixture builder was accepted", err)
	}
}

func fixtureGitObject(t *testing.T, args ...string) string {
	t.Helper()
	body, err := exec.CommandContext(t.Context(), "git", args...).Output()
	requireOK(t, err)
	return strings.TrimSpace(string(body))
}

func TestMigrationFixtureDigestRefusesChangedDatabase(t *testing.T) {
	body, fixture, err := readMigrationFixture("testdata/migrations", 22)
	requireOK(t, err)
	body[len(body)/2] ^= 1
	if fixture.validate(22, body) == nil {
		t.Fatal("modified fixture database was accepted")
	}
}

func TestFixtureSourceIgnoresGitReplacement(t *testing.T) {
	_, fixture, err := readMigrationFixture("testdata/migrations", 22)
	requireOK(t, err)
	objects := fixtureGitObject(t, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	replacement := fixtureGitObject(t, "rev-parse", "HEAD^{tree}")
	directory := t.TempDir()
	fixtureGitObject(t, "init", "--bare", directory)
	t.Setenv("GIT_DIR", directory)
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", objects)
	fixtureGitObject(t, "update-ref", "refs/replace/"+fixture.SourceTree, replacement)
	// The replacement declares a different schema. Verification must read the pin.
	requireOK(t, fixture.verifySource(t.Context()))
}

func TestMigrationReleaseCoverageRefusesUnresolvableProvenance(t *testing.T) {
	directory := t.TempDir()
	for _, name := range []string{"testdata", "testdata/migrations"} {
		requireOK(t, os.MkdirAll(filepath.Join(directory, name), 0700))
		paths, err := filepath.Glob(filepath.Join(name, "schema*"))
		requireOK(t, err)
		for _, path := range paths {
			if !strings.HasSuffix(path, ".json") && !strings.HasSuffix(path, ".sqlite.gz") && !strings.HasSuffix(path, "_build_test.go.txt") {
				continue
			}
			body, err := os.ReadFile(path)
			requireOK(t, err)
			requireOK(t, os.WriteFile(filepath.Join(directory, path), body, 0600))
		}
	}
	_, fixture, err := readMigrationFixture("testdata/migrations", 22)
	requireOK(t, err)
	fixture.SourceTree = strings.Repeat("0", 40)
	metadata, err := json.Marshal(fixture)
	requireOK(t, err)
	stem := filepath.Join(directory, "testdata/migrations/schema99")
	requireOK(t, os.WriteFile(stem+".json", metadata, 0600))
	builder, err := os.ReadFile("testdata/migrations/schema22_build_test.go.txt")
	requireOK(t, err)
	requireOK(t, os.WriteFile(stem+"_build_test.go.txt", builder, 0600))
	body, err := os.ReadFile("testdata/migrations/schema22.sqlite.gz")
	requireOK(t, err)
	requireOK(t, os.WriteFile(stem+".sqlite.gz", body, 0600))
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestMigrationReleaseCoverage$", "-test.v")
	command.Dir = directory
	command.Env = append(os.Environ(), "GIT_DIR="+fixtureGitObject(t, "rev-parse", "--absolute-git-dir"))
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "verify fixture schema99: resolve schema 22 fixture source tree") {
		t.Fatal("release coverage did not refuse the unresolved extra fixture", err, string(output))
	}
}

func TestFixtureProvenanceRefusesTreesOutsideHeadHistory(t *testing.T) {
	directory := t.TempDir()
	for _, suffix := range []string{".json", ".sqlite.gz", "_build_test.go.txt"} {
		body, err := os.ReadFile("testdata/migrations/schema22" + suffix)
		requireOK(t, err)
		requireOK(t, os.WriteFile(filepath.Join(directory, "schema22"+suffix), body, 0600))
	}
	_, fixture, err := readFixture(directory, "schema22")
	requireOK(t, err)
	entries := fixtureGitObject(t, "ls-tree", "--full-tree", fixture.SourceTree)
	blob := fixtureGitObject(t, "rev-parse", fixture.SourceTree+":internal/store/schema.go")
	command := exec.CommandContext(t.Context(), "git", "mktree")
	command.Stdin = strings.NewReader(entries + "\n100644 blob " + blob + "\tfixture-orphan-marker\n")
	tree, err := command.Output()
	requireOK(t, err)
	fixture.SourceTree = strings.TrimSpace(string(tree))
	// This real tree declares the right schema and has a commit, but is not published ancestry.
	requireOK(t, fixture.verifySource(t.Context()))
	orphan := fixtureGitObject(t, "-c", "user.name=fixture", "-c", "user.email=fixture@oberth.ci", "commit-tree", fixture.SourceTree, "-m", "Fixture orphan")
	head := fixtureGitObject(t, "rev-parse", "HEAD")
	objects := fixtureGitObject(t, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	bare := filepath.Join(t.TempDir(), "repository")
	fixtureGitObject(t, "init", "--bare", bare)
	t.Setenv("GIT_DIR", bare)
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", objects)
	fixtureGitObject(t, "update-ref", "refs/heads/published", head)
	fixtureGitObject(t, "symbolic-ref", "HEAD", "refs/heads/published")
	fixtureGitObject(t, "update-ref", "refs/heads/unpublished", orphan)
	metadata, err := json.Marshal(fixture)
	requireOK(t, err)
	requireOK(t, os.WriteFile(filepath.Join(directory, "schema22.json"), metadata, 0600))
	if err := verifyFixtureSources(t.Context(), directory); err == nil || !strings.Contains(err.Error(), "source tree is not in HEAD history") {
		t.Fatal("an unrelated branch made an unpublished fixture source acceptable", err)
	}
}
