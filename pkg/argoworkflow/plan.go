package argoworkflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
)

type planner struct {
	graph             *graph
	credentials       map[*node]bool
	credentialReasons map[*node]string
	credentialReason  string
	omitted           map[*call]bool
	emptyBytes        int
	plan              admissioncontract.Plan
	visits, bytes     int
	nextGroup         int
	level, end        int
	serial            bool
	anchor            int
	declared          []int
	positions         map[int]planPosition
	active            map[*node]bool
	credentialIntent  bool
}

func (g *graph) plan() admissioncontract.Plan { return g.planWithOmissions(nil) }

func (g *graph) planWithOmissions(omitted map[*call]bool) admissioncontract.Plan {
	p := planner{graph: g, credentials: map[*node]bool{}, credentialReasons: map[*node]string{}, omitted: omitted, plan: admissioncontract.Plan{Notify: g.request.Notify, Entries: []admissioncontract.PlanEntry{}, Exact: true}, active: map[*node]bool{}, emptyBytes: emptyPlanBytes()}
	for _, n := range g.nodes {
		p.credentials[n] = g.nodeUsesCredentials(n)
		p.credentialReasons[n] = g.credentialReason(n)
		if p.credentialReasons[n] != "" {
			p.credentialReason = p.credentialReasons[n]
		}
		p.credentialIntent = p.credentialIntent || p.credentials[n]
	}
	end := 0
	for i, c := range workflowOrder(g.roots) {
		if i > 0 {
			p.anchor = p.lastPosition(0)
			if c.suffix == "onExit" {
				p.level = end
			}
		}
		if !p.invoke(c, "") {
			p.plan.Entries = nil
			for _, root := range g.roots {
				p.omit(root)
			}
			p.bytes, p.anchor = 0, 0
			p.placeholder("", g.workflow.Spec.Entrypoint, g.roots[0].target)
			break
		}
		end = max(end, p.end)
	}
	p.orderEntries()
	// Group IDs are display facts, but still count toward the sealed byte bound.
	if raw, _ := json.Marshal(p.plan); len(raw) > admissioncontract.MaxPlanBytes {
		p.plan.Entries, p.bytes, p.anchor = nil, 0, 0
		for _, root := range g.roots {
			p.omit(root)
		}
		p.placeholder("", g.workflow.Spec.Entrypoint, g.roots[0].target)
	}
	return p.plan
}
func (p *planner) invoke(c *call, parent string) bool {
	if c.inspectionOnly {
		return true
	}
	level, serial := p.level, p.serial
	defer func() { p.level, p.serial = level, serial }()
	p.serial = p.serial || c.serial
	p.end = p.level + 1
	base := invocationPath(parent, c.suffix)
	start, size := len(p.plan.Entries), p.bytes
	dynamic := c.dynamic || dynamicItems(c.items)
	if dynamic {
		p.omit(c)
		return p.collapsedCall(c, base)
	}
	success, end := true, p.level
	if len(c.items) > 0 {
		for i, item := range c.items {
			if !p.one(c, loopPath(base, i, item)) {
				success = false
				break
			}
			end = max(end, p.end)
			if p.serial {
				p.level = end
			}
		}
		p.end = end
	} else {
		success = p.one(c, base)
	}
	if success && p.groupHooks(c, base, start) {
		return true
	}
	p.plan.Entries = p.plan.Entries[:start]
	p.bytes = size
	p.omit(c)
	p.level, p.end = level, level+1
	return p.collapsedCall(c, base)
}
func (p *planner) one(c *call, path string) bool {
	if c.target == nil || p.active[c.target] {
		return p.placeholder(path, c.name, c.target)
	}
	start := len(p.plan.Entries)
	if !p.visit(c.target, path, c.name) {
		return false
	}
	if len(c.hooks) == 0 {
		return true
	}
	level, end, anchor := p.level, p.end, p.anchor
	if p.anchor == 0 {
		p.anchor = p.lastPosition(start)
	}
	defer func() { p.level, p.end, p.anchor = level, end, anchor }()
	for _, hook := range c.hooks {
		if c.dag && hook.suffix != "onExit" {
			continue
		}
		if !p.invokeHook(hook, path, level, &end) {
			return false
		}
	}
	return true
}
func (p *planner) groupHooks(c *call, base string, start int) bool {
	if !c.dag || len(c.hooks) == 0 {
		return true
	}
	level, end, anchor := p.level, p.end, p.anchor
	if p.anchor == 0 {
		p.anchor = p.lastPosition(start)
	}
	defer func() { p.level, p.end, p.anchor = level, end, anchor }()
	for _, h := range c.hooks {
		if h.suffix == "onExit" && len(c.items) == 0 {
			continue
		}
		if !p.invokeHook(h, base, level, &end) {
			return false
		}
	}
	return true
}
func dynamicItems(items []wfv1.Item) bool {
	for _, item := range items {
		if strings.Contains(string(item.Value), "{{") {
			return true
		}
	}
	return false
}
func (p *planner) visit(n *node, path, name string) bool {
	if p.visits >= admissioncontract.MaxPlannerVisits {
		return false
	}
	p.visits++
	if leaf(n.template) {
		p.end = p.level + 1
		if name == "" {
			name = n.template.Name
		}
		return p.append(admissioncontract.PlanEntry{Path: path, Name: name, Template: n.key, ReportParameter: n.template.Metadata.Annotations[reportAnnotation], SourceScope: p.graph.planSourceScope(n), CredentialIntent: p.credentials[n], CredentialReason: p.credentialReasons[n]}, true)
	}
	start, size := len(p.plan.Entries), p.bytes
	p.active[n] = true
	defer delete(p.active, n)
	ordered := executionOrder(n.calls)
	base, end, previous, stepGroup := p.level, p.level, p.level, -1
	declared := p.declared
	ends := map[string]int{}
	for _, c := range ordered {
		p.level, p.declared = base, append(slices.Clone(declared), c.declared)
		if c.dag {
			for _, dependency := range c.after {
				p.level = max(p.level, ends[dependency])
			}
		} else {
			if c.stepGroup != stepGroup {
				previous, stepGroup = end, c.stepGroup
			}
			p.level = previous
		}
		if !p.invoke(c, path) {
			p.plan.Entries = p.plan.Entries[:start]
			p.bytes = size
			p.level, p.end, p.declared = base, base+1, declared
			return p.placeholder(path, name, n)
		}
		ends[c.name] = p.end
		end = max(end, p.end)
	}
	p.level, p.end, p.declared = base, end, declared
	return true
}
func (p *planner) placeholder(path, name string, n *node) bool {
	return p.append(p.dynamicEntry(path, name, n), n != nil && leaf(n.template))
}
func (p *planner) dynamicEntry(path, name string, n *node) admissioncontract.PlanEntry {
	p.plan.Exact = false
	template, report := "", ""
	credentialReason := p.credentialReason
	if n != nil {
		template = n.key
		if leaf(n.template) {
			credentialReason = p.credentialReasons[n]
			report = n.template.Metadata.Annotations[reportAnnotation]
		}
		if name == "" {
			name = n.template.Name
		}
	}
	return admissioncontract.PlanEntry{Path: path, Name: name, Template: template, ReportParameter: report, Dynamic: true, CredentialIntent: p.credentialIntent, CredentialReason: credentialReason}
}
func (p *planner) append(entry admissioncontract.PlanEntry, parallel bool) bool {
	raw, err := json.Marshal(entry)
	if err != nil {
		return false
	}
	extra := len(raw)
	if len(p.plan.Entries) > 0 {
		extra++
	}
	overhead := p.emptyBytes
	if p.plan.Exact {
		overhead--
	}
	if len(p.plan.Entries) >= admissioncontract.MaxPlanEntries || p.bytes+extra+overhead > admissioncontract.MaxPlanBytes {
		return false
	}
	if p.positions == nil {
		p.positions = map[int]planPosition{}
	}
	p.positions[len(p.plan.Entries)] = planPosition{level: p.level, declared: p.declared, serial: p.serial, anchor: p.anchor, parallel: parallel}
	p.plan.Entries = append(p.plan.Entries, entry)
	p.bytes += extra
	return true
}
func emptyPlanBytes() int {
	raw, _ := json.Marshal(admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{}, Exact: false})
	return len(raw)
}
func invocationPath(parent, suffix string) string {
	if parent == "" || suffix == "" {
		return parent + suffix
	}
	if strings.HasPrefix(suffix, "[") {
		return parent + suffix
	}
	return parent + "." + suffix
}
func loopPath(base string, index int, item wfv1.Item) string {
	var description any = item
	switch item.GetType() {
	case wfv1.Map:
		vals := []string{}
		for key, value := range item.GetMapVal() {
			vals = append(vals, fmt.Sprintf("%s:%v", key, value))
		}
		slices.Sort(vals)
		description = strings.Join(vals, ",")
	case wfv1.List:
		description = item.GetListVal()
	}
	clean := strings.NewReplacer("(", "", ")", "").Replace(fmt.Sprint(description))
	return fmt.Sprintf("%s(%d:%s)", base, index, clean)
}

func (p *planner) omit(c *call) {
	if p.omitted != nil {
		p.omitted[c] = true
	}
}
