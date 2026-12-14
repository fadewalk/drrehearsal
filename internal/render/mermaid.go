// Package render turns a parsed drill into something a person can read.
//
// YAML is the source of truth for the engine. Diagrams are for the people who
// have to approve, review or operate the drill. Both renderers consume the same
// AST the engine executes, so the picture cannot drift from the run: if a step
// is not in the document, it is not in the diagram either.
package render

import (
	"fmt"
	"sort"
	"strings"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

const (
	nodeStart    = "START"
	nodePassed   = "PASSED"
	nodeAborted  = "ABORTED"
	nodeRolled   = "ROLLEDBACK"
	nodeRollback = "ROLLBACK"
)

// MermaidFlow renders the drill as a Mermaid flowchart: phases as subgraphs,
// one node per step, the happy path solid and every failure path dashed.
func MermaidFlow(d *spec.Drill) string {
	var b strings.Builder
	b.WriteString("flowchart TD\n")
	b.WriteString("  classDef hub fill:#15120f,stroke:#15120f,color:#fbfaf8\n")
	b.WriteString("  classDef pre fill:#f7f6f3,stroke:#c7c1b6,color:#1c1917\n")
	b.WriteString("  classDef sw fill:#fff2e6,stroke:#d97706,color:#7c2d12\n")
	b.WriteString("  classDef vf fill:#eef5ff,stroke:#2563eb,color:#1e3a8a\n")
	b.WriteString("  classDef done fill:#e9f6ec,stroke:#2f855a,color:#1b4332\n")
	b.WriteString("  classDef bad fill:#fdeceb,stroke:#c53030,color:#7f1d1d\n")

	fmt.Fprintf(&b, "  %s([%q]):::hub\n", nodeStart, flowLabel(drillHeadline(d)))

	steps := collectSteps(d)

	if len(steps) > 0 {
		first := steps[0].node
		fmt.Fprintf(&b, "  %s --> %s\n", nodeStart, first)
	}

	// preflight renders as its own gate block: a failure here stops the drill
	// before anything in production is touched.
	var pre, body []numberedStep
	for _, s := range steps {
		if s.phase == spec.PhasePreflight {
			pre = append(pre, s)
		} else {
			body = append(body, s)
		}
	}

	if len(pre) > 0 {
		b.WriteString("  subgraph PF[\"preflight · 闸门：失败即中止，不触碰生产\"]\n")
		b.WriteString("    direction TB\n")
		for _, s := range pre {
			fmt.Fprintf(&b, "    %s[\"%s\"]:::pre\n", s.node, s.label)
		}
		b.WriteString("  end\n")
		// Chain the gate steps so the order is explicit.
		for i := 1; i < len(pre); i++ {
			fmt.Fprintf(&b, "  %s --> %s\n", pre[i-1].node, pre[i].node)
		}
		fmt.Fprintf(&b, "  %s -.->|任一步失败| %s([\"ABORTED · 未执行任何变更\"]):::bad\n", pre[len(pre)-1].node, nodeAborted)
	}

	// Body steps are grouped by phase, keeping document order inside a group
	// and the order phases first appear across groups.
	groups := groupByPhase(body)

	// The gate must hand over to the first body step, otherwise the layout
	// pushes preflight to the side and the picture reads as "switch, then
	// check", which is the opposite of what the engine does.
	if len(pre) > 0 && len(body) > 0 {
		fmt.Fprintf(&b, "  %s --> %s\n", pre[len(pre)-1].node, body[0].node)
	}

	for _, g := range groups {
		cls := phaseClass(g.phase)
		fmt.Fprintf(&b, "  subgraph %s[\"%s\"]\n", phaseID(g.phase), esc(phaseTitle(g.phase)))
		b.WriteString("    direction TB\n")
		for _, s := range g.steps {
			fmt.Fprintf(&b, "    %s[\"%s\"]:::%s\n", s.node, s.label, cls)
		}
		b.WriteString("  end\n")
		for i := 1; i < len(g.steps); i++ {
			fmt.Fprintf(&b, "  %s --> %s\n", g.steps[i-1].node, g.steps[i].node)
		}
	}

	// Happy path across groups.
	for i := 1; i < len(groups); i++ {
		prev := groups[i-1].steps
		cur := groups[i].steps
		if len(prev) == 0 || len(cur) == 0 {
			continue
		}
		fmt.Fprintf(&b, "  %s --> %s\n", prev[len(prev)-1].node, cur[0].node)
	}

	if len(body) > 0 {
		fmt.Fprintf(&b, "  %s --> %s([\"PASSED<br/>实测 RTO / RPO 出数\"]):::done\n", body[len(body)-1].node, nodePassed)
	} else if len(pre) > 0 {
		fmt.Fprintf(&b, "  %s --> %s([\"PASSED<br/>实测 RTO / RPO 出数\"]):::done\n", pre[len(pre)-1].node, nodePassed)
	}

	// Failure path: a failure in any body step unwinds what has already run.
	// One edge per phase keeps the picture readable; drawing one from every
	// node turns the middle of the graph into spaghetti.
	if len(body) > 0 {
		fmt.Fprintf(&b, "  %s[\"逆序回滚已执行步骤<br/>无 rollback 的步骤会被跳过\"]:::bad\n", nodeRollback)
		for _, g := range groups {
			if len(g.steps) == 0 {
				continue
			}
			fmt.Fprintf(&b, "  %s -.->|失败| %s\n", g.steps[len(g.steps)-1].node, nodeRollback)
		}
		fmt.Fprintf(&b, "  %s --> %s([\"ROLLED BACK · 环境已恢复\"]):::bad\n", nodeRollback, nodeRolled)
	}

	return b.String()
}

// MermaidSequence renders the drill as a Mermaid sequence diagram: who talks to
// which system, in what order. This is the view a change advisory board asks
// for, because it answers "which hosts get touched".
func MermaidSequence(d *spec.Drill) string {
	var b strings.Builder
	b.WriteString("sequenceDiagram\n")
	b.WriteString("  autonumber\n")
	b.WriteString("  participant C as drrehearsal\n")

	names := make([]string, 0, len(d.Spec.Targets))
	for name := range d.Spec.Targets {
		names = append(names, name)
	}
	sort.Strings(names)

	alias := map[string]string{}
	for i, name := range names {
		alias[name] = fmt.Sprintf("T%d", i)
		t := d.Spec.Targets[name]
		fmt.Fprintf(&b, "  participant %s as %s (%s)\n", alias[name], escSeq(name), escSeq(t.Executor))
	}

	steps := collectSteps(d)
	currentPhase := ""
	for _, s := range steps {
		if s.phase != currentPhase {
			currentPhase = s.phase
			fmt.Fprintf(&b, "  Note over C: %s\n", escSeq(phaseTitle(currentPhase)))
		}
		target, ok := alias[s.step.Target]
		if !ok {
			fmt.Fprintf(&b, "  C->>C: %s\n", escSeq(s.step.Name))
			continue
		}
		fmt.Fprintf(&b, "  C->>%s: %s\n", target, escSeq(fmt.Sprintf("%s %s", s.step.ID, s.step.Name)))
		reply := expectSummary(s.step.Expect)
		if reply == "" {
			reply = "ok"
		}
		fmt.Fprintf(&b, "  %s-->>C: %s\n", target, escSeq(reply))
	}

	if len(steps) > 0 {
		fmt.Fprintf(&b, "  Note over C: %s\n", escSeq("PASSED · 实测 RTO / RPO 出数"))
	}

	return b.String()
}

type numberedStep struct {
	idx   int
	step  *spec.Step
	node  string
	label string
	phase string
}

type phaseGroup struct {
	phase string
	steps []numberedStep
}

// collectSteps walks preflight and body steps in document order and assigns the
// same numbering the plan output uses.
func collectSteps(d *spec.Drill) []numberedStep {
	var out []numberedStep
	idx := 0

	add := func(s *spec.Step, phase string) {
		idx++
		if s.Phase != "" {
			phase = s.Phase
		}
		target := s.Target
		if t, ok := d.Spec.Targets[s.Target]; ok {
			target = fmt.Sprintf("%s (%s)", s.Target, t.Executor)
		}
		label := fmt.Sprintf("%d %s<br/>%s", idx, esc(s.Name), esc(target))
		if s.Risk == spec.RiskHigh || s.Risk == spec.RiskMedium {
			label += fmt.Sprintf("<br/>%s", strings.ToUpper(s.Risk))
		}
		if s.Approval {
			label += " · 需审批"
		}
		if e := expectSummary(s.Expect); e != "" {
			label += "<br/>expect " + esc(e)
		}
		if s.Measure != nil && s.Measure.RPO != "" {
			label += "<br/>measure RPO"
		}
		if s.ContinueOnError {
			label += "<br/>允许失败继续"
		}
		if s.Parallel {
			label += "<br/>∥ 并行"
		}
		if s.Retries > 0 {
			label += fmt.Sprintf("<br/>重试 %d 次", s.Retries)
		}
		out = append(out, numberedStep{
			idx:   idx,
			step:  s,
			node:  fmt.Sprintf("s%d", idx),
			label: label,
			phase: phase,
		})
	}

	for i := range d.Spec.Preflight {
		add(&d.Spec.Preflight[i], spec.PhasePreflight)
	}
	for i := range d.Spec.Steps {
		add(&d.Spec.Steps[i], "")
	}
	return out
}

func groupByPhase(steps []numberedStep) []phaseGroup {
	var groups []phaseGroup
	index := map[string]int{}
	for _, s := range steps {
		phase := s.phase
		if phase == "" {
			phase = "steps"
		}
		if i, ok := index[phase]; ok {
			groups[i].steps = append(groups[i].steps, s)
			continue
		}
		index[phase] = len(groups)
		groups = append(groups, phaseGroup{phase: phase, steps: []numberedStep{s}})
	}
	return groups
}

func phaseID(phase string) string {
	id := strings.ToUpper(sanitize(phase))
	if id == "" {
		id = "STEPS"
	}
	return "PH_" + id
}

func phaseClass(phase string) string {
	switch phase {
	case spec.PhaseSwitch:
		return "sw"
	case spec.PhaseVerify:
		return "vf"
	case spec.PhasePreflight:
		return "pre"
	default:
		return "sw"
	}
}

func phaseTitle(phase string) string {
	switch phase {
	case spec.PhasePreflight:
		return "preflight · 闸门"
	case spec.PhaseSwitch:
		return "switch · 真实变更"
	case spec.PhaseVerify:
		return "verify · 断言"
	case "":
		return "steps · 未声明 phase"
	default:
		return phase
	}
}

func drillHeadline(d *spec.Drill) string {
	head := d.Metadata.Name
	if d.Metadata.Title != "" {
		head += "<br/>" + d.Metadata.Title
	}
	head += "<br/>" + objectivesSummary(d)
	return head
}

func objectivesSummary(d *spec.Drill) string {
	var parts []string
	if d.Spec.Objectives.RTO > 0 {
		parts = append(parts, "RTO "+d.Spec.Objectives.RTO.Std().String())
	}
	if d.Spec.Objectives.RPO >= 0 {
		parts = append(parts, "RPO "+d.Spec.Objectives.RPO.Std().String())
	}
	if len(parts) == 0 {
		return "no objectives declared"
	}
	return strings.Join(parts, " · ")
}

func expectSummary(e *spec.Expect) string {
	if e == nil {
		return ""
	}
	var parts []string
	if e.Status != 0 {
		parts = append(parts, fmt.Sprintf("status %d", e.Status))
	}
	if e.Equals != "" {
		parts = append(parts, "equals "+e.Equals)
	}
	if e.Contains != "" {
		parts = append(parts, "contains "+e.Contains)
	}
	if e.NotContains != "" {
		parts = append(parts, "not contains "+e.NotContains)
	}
	if e.Regex != "" {
		parts = append(parts, "regex "+e.Regex)
	}
	if e.Prometheus != nil {
		summary := "prom " + e.Prometheus.Query
		if e.Prometheus.Value != nil {
			summary += fmt.Sprintf(" %s %g", e.Prometheus.Compare, *e.Prometheus.Value)
		}
		parts = append(parts, summary)
	}
	if len(e.JSONPath) > 0 {
		keys := make([]string, 0, len(e.JSONPath))
		for k := range e.JSONPath {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			parts = append(parts, k+"="+e.JSONPath[k])
		}
	}
	return strings.Join(parts, " · ")
}

// flowLabel builds the hub label. It is escaped first, then joined with <br/>
// so the explicit line breaks survive.
func flowLabel(s string) string {
	lines := strings.Split(s, "<br/>")
	for i := range lines {
		lines[i] = esc(lines[i])
	}
	return strings.Join(lines, "<br/>")
}

// esc makes text safe inside a Mermaid quoted label.
func esc(s string) string {
	r := strings.NewReplacer(
		"&", "#amp;",
		"\"", "#quot;",
		"<", "#lt;",
		">", "#gt;",
	)
	return r.Replace(s)
}

// escSeq makes text safe inside a sequence message or participant alias.
func escSeq(s string) string {
	if s == "" {
		return "n/a"
	}
	return esc(s)
}

func sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == ' ':
			b.WriteRune('_')
		}
	}
	return b.String()
}
