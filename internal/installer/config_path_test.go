package installer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveConfigPathRefusesEmpty(t *testing.T) {
	path, err := ResolveConfigPath("")
	if path != "" || !os.IsNotExist(err) {
		t.Fatalf("empty configuration path: got %q, %v; want missing path", path, err)
	}
}

func TestCustodyPreservesCallerPath(t *testing.T) {
	for _, existing := range []bool{false, true} {
		parent := t.TempDir()
		alias := filepath.Join(t.TempDir(), "config")
		if err := os.Symlink(parent, alias); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(alias, "oberth", "profile")
		if existing {
			if err := os.MkdirAll(path, 0700); err != nil {
				t.Fatal(err)
			}
		}
		c, err := OpenConfigDir(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = c.save("private", []byte("fixture")); err != nil {
			t.Fatal(err)
		}
		physical, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		if c.root.Name() != physical {
			t.Error("custody must open the resolved path checked by the checkout guard")
		}
		if got := c.pathFor("private"); got != filepath.Join(path, "private") {
			t.Error("custody changed the caller's profile path", got)
		}
		if err = c.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckoutGuardResolvesLinkedMissingAncestors(t *testing.T) {
	checkout := t.TempDir()
	if err := os.Mkdir(filepath.Join(checkout, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(checkout, "nested")
	if err := os.Mkdir(inside, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "config")
	if err := os.Symlink(inside, alias); err != nil {
		t.Fatal(err)
	}
	t.Chdir(checkout)
	if c, err := OpenConfigDir(filepath.Join(alias, "missing", "profile")); err == nil {
		_ = c.Close()
		t.Fatal("linked missing profile inside checkout accepted")
	}
}

func TestResolveConfigPathRefusesBrokenAndLoopedLinks(t *testing.T) {
	for _, target := range []string{"absent", "link"} {
		dir := t.TempDir()
		link := filepath.Join(dir, "link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if _, err := ResolveConfigPath(filepath.Join(link, "missing")); err == nil {
			t.Fatal("unresolvable link accepted", target)
		}
	}
}
