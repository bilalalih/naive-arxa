package modules

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/bilalalih/naive_arva/core"
)

type StackBuilder struct {
	TopKCandidates int
	MMRLambda      float64
}

type scoredItem struct {
	ID          string
	FinalScore  float64
	TokenVector []string
}

func (sb *StackBuilder) BuildStack(heap *core.Heap, obs core.Observation, goals []core.Goal, maxFrames int) core.Stack {
	st := core.NewStack(maxFrames)
	if maxFrames <= 0 {
		return st
	}
	goal := core.PickTopGoal(goals)

	qTokens := tokenize(goal.Description + " " + goal.SuccessHint + " " + obs.Raw)

	now := time.Now()
	cands := make([]scoredItem, 0, heap.Len())

	for id, it := range heap.Items {
		itTokens := tokenize(it.Title + " " + it.Text + " " + strings.Join(it.Tags, " "))
		rel := lexicalOverlapScore(qTokens, itTokens)
		rec := recencyScore(now, it.AccessAt)
		imp := clamp01(it.Importance)
		base := 0.55*rel + 0.25*rec + 0.20*imp

		cands = append(cands, scoredItem{
			ID:          id,
			FinalScore:  base,
			TokenVector: itTokens,
		})
	}

	sort.Slice(cands, func(i, j int) bool { return cands[i].FinalScore > cands[j].FinalScore })
	if sb.TopKCandidates > 0 && len(cands) > sb.TopKCandidates {
		cands = cands[:sb.TopKCandidates]
	}

	selected := make([]scoredItem, 0, maxFrames)
	for len(selected) < maxFrames && len(cands) > 0 {
		bestIdx := -1
		bestMMR := -1e9
		for i := range cands {
			rel := cands[i].FinalScore
			div := 0.0
			for _, s := range selected {
				div = math.Max(div, jaccard(cands[i].TokenVector, s.TokenVector))
			}
			mmr := sb.MMRLambda*rel - (1.0-sb.MMRLambda)*div
			if mmr > bestMMR {
				bestMMR = mmr
				bestIdx = i
			}
		}
		selected = append(selected, cands[bestIdx])
		cands = append(cands[:bestIdx], cands[bestIdx+1:]...)
	}

	ctxRefs := make([]string, 0, len(selected))
	for _, s := range selected {
		ctxRefs = append(ctxRefs, s.ID)
	}

	frame := core.StackFrame{
		GoalRef:        goal.ID,
		ObservationRef: core.StableID("obs", obs.Raw, obs.Timestamp.String()),
		ContextRefs:    ctxRefs,
		Scratch:        map[string]string{},
	}
	st.Frames = append(st.Frames, frame)
	return st
}

func tokenize(s string) []string {
	s = strings.ToLower(s)
	repl := strings.NewReplacer(".", " ", ",", " ", ":", " ", ";", " ", "(", " ", ")", " ", "[", " ", "]", " ", "{", " ", "}", " ", "\t", " ", "\n", " ")
	s = repl.Replace(s)
	parts := strings.Fields(s)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) >= 2 {
			out = append(out, p)
		}
	}
	return out
}

func lexicalOverlapScore(query, doc []string) float64 {
	if len(query) == 0 || len(doc) == 0 {
		return 0
	}
	q := map[string]bool{}
	for _, t := range query {
		q[t] = true
	}
	hit := 0
	seen := map[string]bool{}
	for _, t := range doc {
		if seen[t] {
			continue
		}
		seen[t] = true
		if q[t] {
			hit++
		}
	}
	den := math.Max(10.0, float64(len(q)))
	return clamp01(float64(hit) / den)
}

func recencyScore(now, t time.Time) float64 {
	if t.IsZero() {
		return 0
	}
	age := now.Sub(t).Seconds()
	return math.Exp(-age / (30 * 60))
}

func jaccard(a, b []string) float64 {
	setA := map[string]bool{}
	for _, x := range a {
		setA[x] = true
	}
	inter := 0
	union := len(setA)
	for _, y := range b {
		if setA[y] {
			inter++
		} else {
			union++
		}
	}
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}
