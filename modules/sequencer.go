package modules

import (
	"fmt"
	"math/rand"
	"strings"

	"github.com/bilalalih/arxavit/core"
)

const (
	TemplateOrdered = "ordered_execute_verify"
	TemplateChaotic = "chaotic_expand_retrieve"
)

type Sequencer struct {
	Rand          *rand.Rand
	StallThresh   int
	LowConfThresh float64
}

func (s *Sequencer) ChooseTemplate(stallCount int, lastCycleConfidence float64) string {
	if stallCount >= s.StallThresh || lastCycleConfidence < s.LowConfThresh {
		return TemplateChaotic
	}
	return TemplateOrdered
}

func (s *Sequencer) Step(template string, heap *core.Heap, stack *core.Stack, obs core.Observation, goals []core.Goal) []core.Proposal {
	if len(stack.Frames) == 0 {
		return []core.Proposal{{Type: core.PropRetrieve, Title: "No stack", Details: "Nothing selected", Confidence: 0.2}}
	}
	stack.Frames[0].ActiveTemplate = template

	switch template {
	case TemplateChaotic:
		return s.chaotic(heap, stack, obs, goals)
	default:
		return s.ordered(heap, stack, obs, goals)
	}
}

func (s *Sequencer) ordered(heap *core.Heap, stack *core.Stack, obs core.Observation, goals []core.Goal) []core.Proposal {
	g := core.PickTopGoal(goals)
	ctx := summarizeContext(heap, stack.Frames[0].ContextRefs, 700)

	plan := fmt.Sprintf(
		"Plan (ordered): interpret obs → minimal tool call → verify → commit.\nGoal: %s\nObs: %s\nContext:\n%s",
		g.Description, obs.Raw, ctx,
	)

	// v0: emit a safe default tool call suggestion when we see “error”
	var tool core.Proposal
	if strings.Contains(strings.ToLower(obs.Raw), "error") || strings.Contains(strings.ToLower(obs.Raw), "fail") {
		tool = core.Proposal{
			Type:        core.PropToolCall,
			Title:       "Run tests",
			Details:     "Run go tests to get a concrete failing signal.",
			ToolName:    "go_test",
			ToolArgs:    []string{"./..."},
			Confidence:  0.70,
			EntropyCost: 0.05,
		}
	} else {
		tool = core.Proposal{
			Type:        core.PropToolCall,
			Title:       "List files",
			Details:     "Get environment visibility.",
			ToolName:    "ls",
			ToolArgs:    []string{"-la"},
			Confidence:  0.65,
			EntropyCost: 0.05,
		}
	}

	return []core.Proposal{
		{Type: core.PropPlan, Title: "Ordered plan", Details: plan, Confidence: 0.80, EntropyCost: 0.05},
		tool,
		{Type: core.PropVerify, Title: "Verify", Details: orderedVerify(g), Confidence: 0.70, EntropyCost: 0.02},
		{Type: core.PropCommit, Title: "Commit", Details: "Commit what we learned to heap.", Confidence: 0.70, EntropyCost: 0.02},
	}
}

func (s *Sequencer) chaotic(heap *core.Heap, stack *core.Stack, obs core.Observation, goals []core.Goal) []core.Proposal {
	// Controlled exploration: suggest a probe tool call
	probe := core.Proposal{
		Type:        core.PropToolCall,
		Title:       "Probe: search for relevant lines",
		Details:     "Use grep to find likely relevant parts (broad).",
		ToolName:    "grep",
		ToolArgs:    []string{"-RIn", "TODO|FIXME|error|fail", "."},
		Confidence:  0.45,
		EntropyCost: 0.35,
	}

	return []core.Proposal{
		{Type: core.PropRetrieve, Title: "Expand context", Details: "Increase diversity of retrieved heap items.", Confidence: 0.45, EntropyCost: 0.35},
		{Type: core.PropPlan, Title: "Chaotic plan", Details: "Run a probe to reduce uncertainty; then return to ordered.", Confidence: 0.50, EntropyCost: 0.30},
		probe,
		{Type: core.PropVerify, Title: "Verify uncertainty drop", Details: "Did we obtain a clearer error/constraint?", Confidence: 0.50, EntropyCost: 0.10},
		{Type: core.PropCommit, Title: "Commit discoveries", Details: "Store new constraints/errors as facts/traces.", Confidence: 0.60, EntropyCost: 0.10},
	}
}

func orderedVerify(g core.Goal) string {
	if g.SuccessHint != "" {
		return fmt.Sprintf("Verify progress toward: %q", g.SuccessHint)
	}
	return "Verify progress (tests pass / expected output / user confirms)."
}

func summarizeContext(heap *core.Heap, ids []string, maxChars int) string {
	var b strings.Builder
	used := 0
	for _, id := range ids {
		it := heap.Get(id)
		if it == nil {
			continue
		}
		line := fmt.Sprintf("[%s:%s] %s — %s\n", it.Type, it.ID, it.Title, trim(it.Text, 140))
		if used+len(line) > maxChars {
			break
		}
		b.WriteString(line)
		used += len(line)
	}
	if b.Len() == 0 {
		return "(empty)"
	}
	return b.String()
}

func trim(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
