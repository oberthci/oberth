package argojob

import "testing"

func TestHoldGitArgv(t *testing.T) {
	for _, tc := range []struct {
		name  string
		argv  []string
		allow bool
	}{
		{"status", []string{"git", "status", "--short"}, true},
		{"log", []string{"git", "--no-pager", "log", "-1"}, true},
		{"show", []string{"/usr/bin/git", "-C", "/work/src", "show", "HEAD"}, true},
		{"git-dir", []string{"git", "--git-dir=/work/src/.git", "update-ref", "HEAD", "main"}, false},
		{"work-tree", []string{"git", "--work-tree", "/work/src", "diff"}, true},
		{"separate attr source", []string{"git", "--attr-source", "HEAD", "status"}, true},
		{"alias", []string{"git", "-c", "alias.inspect=commit", "inspect"}, false},
		{"worktree apply", []string{"git", "apply", "-"}, true},
		{"apply strip", []string{"git", "apply", "-p3", "-"}, true},
		{"apply path", []string{"git", "apply", "--", "--index"}, true},
		{"index apply", []string{"git", "apply", "--index", "-"}, false},
		{"cached apply", []string{"git", "apply", "--cach", "-"}, false},
		{"three-way apply", []string{"git", "apply", "-v3", "-"}, false},
		{"intent to add", []string{"git", "apply", "-N", "-"}, false},
		{"other command", []string{"printf", "git commit"}, true},
		{"Git ref helper", []string{"/usr/lib/git-core/git-update-ref", "refs/heads/repair", "HEAD"}, false},
		{"Git hash helper write", []string{"git-hash-object", "-w", "file.txt"}, false},
		{"Git hash helper read", []string{"git-hash-object", "file.txt"}, true},
		{"env read", []string{"env", "GIT_OPTIONAL_LOCKS=0", "git", "status"}, true},
		{"env write", []string{"env", "git", "update-ref", "refs/heads/repair", "HEAD"}, false},
		{"env assignment write", []string{"env", "GIT_OPTIONAL_LOCKS=0", "git", "hash-object", "-w", "file.txt"}, false},
		{"log output", []string{"git", "log", "--output=report.txt"}, false},
		{"diff output abbreviation", []string{"git", "diff", "--outp", "report.txt"}, false},
		{"diff path named output", []string{"git", "diff", "--", "--output"}, true},
		{"hash write", []string{"git", "hash-object", "-w", "file.txt"}, false},
		{"hash read", []string{"git", "hash-object", "file.txt"}, true},
		{"branch query", []string{"git", "branch", "--show-current"}, true},
		{"branch all", []string{"git", "branch", "-a"}, true},
		{"remote verbose", []string{"git", "remote", "-v"}, true},
		{"config get", []string{"git", "config", "--get", "core.bare"}, true},
		{"tag list", []string{"git", "tag", "-l"}, true},
		{"stash list", []string{"git", "stash", "list"}, true},
		{"reflog show", []string{"git", "reflog", "show"}, true},
		{"reflog head", []string{"git", "reflog", "HEAD"}, true},
		{"remote show", []string{"git", "remote", "show"}, true},
		{"tag pattern", []string{"git", "tag", "-l", "release-*"}, true},
		{"branch pattern", []string{"git", "branch", "--list", "fix/*"}, true},
		{"tag list with separator", []string{"git", "tag", "--list", "--", "-example"}, true},
		{"branch patterns", []string{"git", "branch", "--list", "main", "fix/*"}, true},
		{"branch with write option", []string{"git", "branch", "--list", "--delete", "main"}, false},
		{"tag with write option", []string{"git", "tag", "-l", "-d", "release"}, false},
		{"branch delete after pattern", []string{"git", "branch", "--list", "main", "-D"}, false},
		{"branch rename after pattern", []string{"git", "branch", "--list", "main", "-m", "other"}, false},
		{"branch short list creates", []string{"git", "branch", "-l", "repair"}, false},
		{"tag delete after patterns", []string{"git", "tag", "-l", "v1", "v2", "--delete"}, false},
		{"remote show by name", []string{"git", "remote", "show", "origin"}, false},
		{"remote set head", []string{"git", "remote", "set-head", "origin", "main"}, false},
		{"reflog head with option", []string{"git", "reflog", "HEAD", "--output=report.txt"}, false},
		{"reflog delete", []string{"git", "reflog", "delete", "HEAD@{1}"}, false},
		{"symbolic ref", []string{"git", "symbolic-ref", "HEAD"}, true},
		{"worktree list", []string{"git", "worktree", "list"}, true},
		{"format patch", []string{"git", "format-patch", "--stdout", "HEAD~1"}, true},
		{"ls remote", []string{"git", "ls-remote", "origin"}, true},
		{"remote add", []string{"git", "remote", "add", "origin", "url"}, false},
		{"config set", []string{"git", "config", "core.bare", "true"}, false},
		{"tag create", []string{"git", "tag", "release"}, false},
		{"stash drop", []string{"git", "stash", "drop"}, false},
		{"reflog expire", []string{"git", "reflog", "expire", "--all"}, false},
		{"symbolic ref write", []string{"git", "symbolic-ref", "HEAD", "refs/heads/main"}, false},
		{"worktree add", []string{"git", "worktree", "add", "other"}, false},
		{"format patch files", []string{"git", "format-patch", "HEAD~1"}, false},
		{"fetch write", []string{"git", "fetch"}, false},
		{"branch create", []string{"git", "branch", "repair"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if allow := allowsHoldGit(tc.argv); allow != tc.allow {
				t.Fatalf("allowed %v, want %v", allow, tc.allow)
			}
		})
	}
	for _, command := range []string{"status", "diff", "log", "show"} {
		t.Run("attr source "+command, func(t *testing.T) {
			argv := []string{"git", "--attr-source=HEAD", command}
			if !allowsHoldGit(argv) {
				t.Fatal("read refused", argv)
			}
		})
	}
}
