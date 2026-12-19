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
		{"alias", []string{"git", "-c", "alias.inspect=commit", "inspect"}, false},
		{"worktree apply", []string{"git", "apply", "-"}, true},
		{"apply strip", []string{"git", "apply", "-p3", "-"}, true},
		{"apply path", []string{"git", "apply", "--", "--index"}, true},
		{"index apply", []string{"git", "apply", "--index", "-"}, false},
		{"cached apply", []string{"git", "apply", "--cach", "-"}, false},
		{"three-way apply", []string{"git", "apply", "-v3", "-"}, false},
		{"intent to add", []string{"git", "apply", "-N", "-"}, false},
		{"other command", []string{"printf", "git commit"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if allow := allowsHoldGit(tc.argv); allow != tc.allow {
				t.Fatalf("allowed %v, want %v", allow, tc.allow)
			}
		})
	}
}
