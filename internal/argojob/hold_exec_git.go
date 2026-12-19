package argojob

import (
	"path/filepath"
	"strings"
)

// Inspect Git argv directly. The patch inventory still checks metadata changes
// made by programs whose behavior cannot be determined from their argv.
func allowsHoldGit(argv []string) bool {
	if filepath.Base(argv[0]) != "git" {
		return true
	}
	for args := argv[1:]; len(args) > 0; args = args[1:] {
		option, _, joined := strings.Cut(args[0], "=")
		switch option {
		case "--version", "-v", "--help", "-h":
			return true
		case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env":
			if !joined && len(args) > 1 {
				args = args[1:]
			}
		case "--exec-path":
			if !joined {
				return true
			}
		case "--html-path", "--man-path", "--info-path":
			return true
		case "--no-pager", "-P", "--paginate", "-p", "--no-optional-locks", "--no-replace-objects",
			"--no-lazy-fetch", "--no-advice", "--bare", "--literal-pathspecs", "--glob-pathspecs",
			"--noglob-pathspecs", "--icase-pathspecs":
		default:
			return allowsHoldGitCommand(args)
		}
	}
	return true
}

func allowsHoldGitCommand(args []string) bool {
	switch args[0] {
	case "status", "diff", "log", "show", "grep", "blame", "describe", "cat-file",
		"rev-parse", "rev-list", "ls-files", "ls-tree", "show-ref", "for-each-ref",
		"merge-base", "diff-files", "diff-index", "diff-tree", "name-rev", "shortlog",
		"check-ignore", "check-attr", "help", "version":
		return true
	case "apply":
		return allowsHoldGitApply(args[1:])
	}
	return false
}

func allowsHoldGitApply(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "--") {
			option, _, _ := strings.Cut(arg, "=")
			for _, writes := range []string{"--3way", "--cached", "--index", "--intent-to-add", "--build-fake-ancestor"} {
				if strings.HasPrefix(writes, option) {
					return false
				}
			}
		} else if strings.HasPrefix(arg, "-") {
			short := strings.TrimLeft(arg[1:], "Rvqz")
			if strings.HasPrefix(short, "3") || strings.HasPrefix(short, "N") {
				return false
			}
		}
	}
	return true
}
