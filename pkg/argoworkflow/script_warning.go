package argoworkflow

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/sourcecontract"
	core "k8s.io/api/core/v1"
)

type scriptUse struct {
	file, where string
	direct      bool
}

func (g *graph) scriptWarnings(lookup func(context.Context, []string) map[string]uint32) {
	if lookup == nil {
		return
	}
	uses := g.sourceScripts()
	if len(uses) == 0 {
		return
	}
	var paths []string
	seen := make(map[string]bool)
	for _, use := range uses {
		if !seen[use.file] {
			paths = append(paths, use.file)
			seen[use.file] = true
		}
	}
	modes := lookup(g.ctx, paths)
	if modes == nil {
		return
	}
	for _, use := range uses {
		f := admissioncontract.Finding{Advisory: true, Path: use.where}
		switch mode, exists := modes[use.file]; {
		case !exists:
			f.Code, f.Reason = "script_missing", "source script is missing"
			f.Remedy = "Check the path or commit the script"
		case use.direct && mode == 0o100644:
			f.Code, f.Reason = "script_mode", "source script is not executable"
			f.Remedy = "Use an interpreter or commit mode 100755"
		default:
			continue
		}
		if name := fmt.Sprintf(" (%q)", use.file); len(f.Remedy)+len(name) <= 120 {
			f.Remedy += name
		}
		g.findings = append(g.findings, f)
	}
}

func (g *graph) sourceScripts() []scriptUse {
	var uses []scriptUse
	for _, n := range g.nodes {
		if !g.inventory.hasMain(n) {
			continue
		}
		for _, c := range containers(n.template) {
			if !c.main {
				continue
			}
			if use, ok := containerScript(c.container, n.path+c.path); ok {
				uses = append(uses, use)
			}
		}
	}
	return uses
}

// Only literal argv positions have a known meaning here. Shell programs,
// image commands and files outside the main source can be produced elsewhere.
func containerScript(c *core.Container, where string) (scriptUse, bool) {
	if len(c.Command) == 0 {
		return scriptUse{}, false
	}
	argv := slices.Concat(c.Command, c.Args)
	index := scriptIndex(argv)
	if index < 0 || path.IsAbs(argv[index]) || strings.ContainsAny(c.WorkingDir+argv[index], "${}") {
		return scriptUse{}, false
	}
	file, inside := strings.CutPrefix(path.Join(c.WorkingDir, argv[index]), "/work/src/")
	if !inside || sourcecontract.ValidateFilePath(file) != nil {
		return scriptUse{}, false
	}
	if index < len(c.Command) {
		where += fmt.Sprintf(".command[%d]", index)
	} else {
		where += fmt.Sprintf(".args[%d]", index-len(c.Command))
	}
	return scriptUse{file: file, where: where, direct: index == 0}, true
}

func scriptIndex(argv []string) int {
	switch path.Base(argv[0]) {
	case "sh", "bash", "dash", "ash", "ksh", "zsh", "python", "python3", "node", "ruby", "perl":
		for i := 1; i < len(argv); i++ {
			switch argv[i] {
			case "--":
				if i+1 < len(argv) {
					return i + 1
				}
				return -1
			case "-u", "-x", "-B", "-eu", "-eux":
				continue
			}
			if strings.HasPrefix(argv[i], "-") {
				return -1
			}
			return i
		}
	default:
		if strings.Contains(argv[0], "/") {
			return 0
		}
		switch path.Ext(argv[0]) {
		case ".sh", ".bash", ".py", ".js", ".rb", ".pl":
			return 0
		}
	}
	return -1
}
