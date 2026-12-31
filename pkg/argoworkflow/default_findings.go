package argoworkflow

import (
	"fmt"
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

// Argo reports a non-leaf timeout by type alone. Retain the native refusal
// and attribute only fields absent from the authored template.
func nativeTemplateFinding(group []*node, path, detail string) admissioncontract.Finding {
	for _, n := range group {
		if n.authored == nil || (n.template.DAG == nil && n.template.Steps == nil) {
			continue
		}
		kind := string(n.template.GetType())
		var f admissioncontract.Finding
		switch {
		case n.authored.Timeout == "" && n.template.Timeout != "" && strings.HasSuffix(detail, kind+" template doesn't support timeout field"):
			f = finding(n.path+".timeout", "defaults_timeout")
		case strings.HasPrefix(path, n.path+".inputs.artifacts[") && n.inheritedSource(path):
			f = finding(path, "defaults_path")
		default:
			continue
		}
		f.Reason = fmt.Sprintf(f.Reason, strings.ToLower(kind))
		return f
	}
	return finding(path, "native")
}

// Resource templates refuse the whole input. A DAG or steps template can
// inherit the plugin alone, so check the origin of its path separately.
func (n *node) inheritedSource(path string) bool {
	if n.authored == nil {
		return false
	}
	for _, a := range n.template.Inputs.Artifacts {
		if a.Plugin == nil || a.Plugin.Name != "oberth" {
			continue
		}
		own := n.authored.Inputs.GetArtifactByName(a.Name)
		if path == "" {
			if own == nil || own.Plugin == nil {
				return true
			}
		} else if path == n.path+".inputs.artifacts["+a.Name+"].path" && (own == nil || own.Path == "") {
			return true
		}
	}
	return false
}
