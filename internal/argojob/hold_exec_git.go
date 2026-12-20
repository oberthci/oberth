package argojob

import (
	"path/filepath"
	"slices"
	"strings"
)

// Recognize explicit Git writes early. The hold owner protects the metadata
// independently of how the inspection is invoked.
func allowsHoldGit(argv []string) bool {
	for len(argv) > 0 && filepath.Base(argv[0]) == "env" {
		argv = holdEnvCommand(argv[1:])
	}
	if len(argv) == 0 {
		return true
	}
	name := filepath.Base(argv[0])
	if name == "git" {
		return allowsHoldGitCommand(holdGitCommand(argv[1:]))
	}
	if command, ok := strings.CutPrefix(name, "git-"); ok {
		return allowsHoldGitCommand(append([]string{command}, argv[1:]...))
	}
	return true
}

func holdEnvCommand(args []string) []string {
	for len(args) > 0 {
		option, _, joined := strings.Cut(args[0], "=")
		switch option {
		case "--":
			// Options end here, followed by any assignments and the command.
			args = args[1:]
			for len(args) > 0 && strings.Contains(args[0], "=") {
				args = args[1:]
			}
			return args
		case "-", "-i", "--ignore-environment":
		case "-u", "--unset", "-C", "--chdir":
			if !joined && len(args) > 1 {
				args = args[1:]
			}
		default:
			if strings.HasPrefix(option, "-") {
				return nil
			}
			if !joined {
				return args
			}
		}
		args = args[1:]
	}
	return nil
}

func holdGitCommand(args []string) []string {
	for len(args) > 0 {
		option, _, joined := strings.Cut(args[0], "=")
		switch option {
		case "--version", "-v", "--help", "-h", "--html-path", "--man-path", "--info-path":
			return nil
		case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env", "--attr-source":
			if !joined && len(args) > 1 {
				args = args[1:]
			}
		case "--exec-path":
			if !joined {
				return nil
			}
		case "--no-pager", "-P", "--paginate", "-p", "--no-optional-locks", "--no-replace-objects",
			"--no-lazy-fetch", "--no-advice", "--bare", "--literal-pathspecs", "--glob-pathspecs",
			"--noglob-pathspecs", "--icase-pathspecs":
		default:
			return args
		}
		args = args[1:]
	}
	return nil
}

func allowsHoldGitCommand(args []string) bool {
	if len(args) == 0 {
		return true
	}
	switch args[0] {
	case "diff", "log", "show", "diff-files", "diff-index", "diff-tree":
		return !holdGitOption(args[1:], "--output")
	case "status", "grep", "blame", "describe", "cat-file",
		"rev-parse", "rev-list", "ls-files", "ls-tree", "show-ref", "for-each-ref",
		"merge-base", "name-rev", "shortlog",
		"check-ignore", "check-attr", "help", "version", "ls-remote":
		return true
	case "hash-object":
		return !holdGitOption(args[1:], "-w")
	case "branch", "remote", "tag":
		return allowsHoldGitListing(args)
	case "config", "symbolic-ref", "worktree":
		return allowsHoldGitQuery(args)
	case "reflog", "stash", "format-patch":
		return allowsHoldGitHistory(args)
	case "apply":
		return allowsHoldGitApply(args[1:])
	}
	return false
}

// These queries are also safe in source-free holds, where there is no Git checkpoint.
func allowsHoldGitListing(args []string) bool {
	if len(args) == 1 {
		return true
	}
	if args[0] == "branch" && args[1] == "--list" || args[0] == "tag" && slices.Contains([]string{"-l", "--list"}, args[1]) {
		return holdGitListPatterns(args[2:])
	}
	if len(args) != 2 {
		return args[0] == "remote" && len(args) == 3 && args[1] == "get-url"
	}
	switch args[0] {
	case "branch":
		return slices.Contains([]string{"--show-current", "-a", "--all", "-r", "--remotes", "-l", "--list"}, args[1])
	case "remote":
		return slices.Contains([]string{"-v", "--verbose", "show"}, args[1])
	}
	return false
}

func holdGitListPatterns(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return true
		}
		if strings.HasPrefix(arg, "-") {
			return false
		}
	}
	return true
}

func allowsHoldGitQuery(args []string) bool {
	switch len(args) {
	case 2:
		switch args[0] {
		case "config":
			return slices.Contains([]string{"-l", "--list"}, args[1])
		case "symbolic-ref":
			return !strings.HasPrefix(args[1], "-")
		case "worktree":
			return args[1] == "list"
		}
	case 3:
		switch args[0] {
		case "config":
			return slices.Contains([]string{"--get", "--get-all", "--get-regexp", "get"}, args[1])
		case "symbolic-ref":
			return slices.Contains([]string{"-q", "--quiet", "--short"}, args[1])
		}
	}
	return false
}

func allowsHoldGitHistory(args []string) bool {
	switch args[0] {
	case "reflog":
		return len(args) == 1 || len(args) == 2 && args[1] == "HEAD" || args[1] == "show" && !holdGitOption(args[2:], "--output")
	case "stash":
		return len(args) >= 2 && slices.Contains([]string{"list", "show"}, args[1]) && !holdGitOption(args[2:], "--output")
	case "format-patch":
		return holdGitOption(args[1:], "--stdout") && !holdGitOption(args[1:], "--output-directory") && !holdGitOption(args[1:], "--output")
	}
	return false
}

func holdGitOption(args []string, name string) bool {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		option, _, _ := strings.Cut(arg, "=")
		if option == name || len(option) > 2 && strings.HasPrefix(option, "--") && strings.HasPrefix(name, option) {
			return true
		}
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
