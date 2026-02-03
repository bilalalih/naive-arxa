package modules

import (
	"sort"
	"strings"

	"github.com/bilalalih/naive_arva/core"
)

type Evaluator struct {
	WGoal    float64
	WEpistem float64
	WRisk    float64
	WEntropy float64

	lastConf float64
}

func (e *Evaluator) LastConfidence() float64 {
	if e.lastConf == 0 {
		return 1.0
	}
	return e.lastConf
}

func (e *Evaluator) Score(proposals []core.Proposal, goal core.Goal, obs core.Observation) ([]core.Proposal, float64, float64) {
	type ps struct {
		p     core.Proposal
		score float64
	}
	all := make([]ps, 0, len(proposals))
	for _, p := range proposals {
		goalScore := goalProxy(p, goal)
		epiScore := epistemicProxy(p)
		risk := riskProxy(p)
		score := e.WGoal*goalScore + e.WEpistem*epiScore - e.WRisk*risk - e.WEntropy*p.EntropyCost
		all = append(all, ps{p: p, score: score})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].score > all[j].score })

	ranked := make([]core.Proposal, 0, len(all))
	for _, x := range all {
		ranked = append(ranked, x.p)
	}
	bestScore := 0.0
	bestConf := 0.2
	if len(all) > 0 {
		bestScore = all[0].score
		bestConf = clamp01(all[0].p.Confidence)
	}
	e.lastConf = bestConf
	return ranked, bestScore, bestConf
}

func goalProxy(p core.Proposal, g core.Goal) float64 {
	s := strings.ToLower(p.Title + " " + p.Details)
	h := strings.ToLower(g.Description + " " + g.SuccessHint)
	if g.SuccessHint != "" && strings.Contains(s, strings.ToLower(g.SuccessHint)) {
		return 1.0
	}
	// cheap overlap
	q := tokenize(h)
	d := tokenize(s)
	return lexicalOverlapScore(q, d)
}

func epistemicProxy(p core.Proposal) float64 {
	switch p.Type {
	case core.PropRetrieve, core.PropVerify:
		return 0.9
	case core.PropToolCall:
		// tool calls can be epistemic if probing
		if strings.Contains(strings.ToLower(p.Title+p.Details), "probe") {
			return 0.85
		}
		return 0.55
	case core.PropPlan:
		return 0.5
	case core.PropCommit:
		return 0.6
	default:
		return 0.4
	}
}

func riskProxy(p core.Proposal) float64 {
	switch p.Type {
	case core.PropToolCall:
		// tools are bounded by allowlist, but still “riskier” than planning
		return 0.35 + 0.45*p.EntropyCost
	case core.PropCommit, core.PropPlan:
		return 0.1
	default:
		return 0.25
	}
}
