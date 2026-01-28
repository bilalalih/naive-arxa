// arxavit_v0.go
//
// ARXAviT v0 (Go) — minimal, buildable kernel that enforces:
// - Variable Heap (persistent, evictable)
// - Fixed Stack (working set) that fills/flushes each cycle
// - Sequencer with 2 templates:
//  1. OrderedExecuteVerify (low entropy)
//  2. ChaoticExpandRetrieve (higher entropy; controlled exploration)
//
// This is not a full “coding agent”. It’s the cognitive runtime you can attach to anything.
// The HostAdapter here is a CLI toy: it reads an observation line, and prints proposed actions.
//
// Run: go run arxavit_v0.go
package main

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"strings"
	"time"
)

//
// --------------------------- Core Types ---------------------------
//

type HeapItemType string

const (
	ItemFact     HeapItemType = "fact"
	ItemSkill    HeapItemType = "skill"
	ItemTemplate HeapItemType = "template"
	ItemTrace    HeapItemType = "trace"
	ItemGoal     HeapItemType = "goal"
)

type HeapItem struct {
	ID         string
	Type       HeapItemType
	Title      string
	Text       string
	Tags       []string
	Importance float64   // operator-assigned or learned later; [0..1] recommended
	CreatedAt  time.Time // for recency
	AccessAt   time.Time // for recency/usage
}

type Heap struct {
	Items map[string]*HeapItem
	// crude “capacity”; evict if exceeded (variable heap, but bounded in practice)
	MaxItems int
}

type Goal struct {
	ID          string
	Description string
	SuccessHint string // in v0, a string we try to match in proposals/verification
	Priority    float64
}

type Observation struct {
	Raw       string
	Timestamp time.Time
}

type ProposalType string

const (
	PropRetrieve ProposalType = "retrieve"
	PropPlan     ProposalType = "plan"
	PropAction   ProposalType = "action"
	PropVerify   ProposalType = "verify"
	PropCommit   ProposalType = "commit"
)

type Proposal struct {
	Type        ProposalType
	Title       string
	Details     string
	Confidence  float64 // [0..1]
	EntropyCost float64 // how “exploratory” it is (used by template switching)
}

type StackFrame struct {
	GoalRef        string
	ObservationRef string
	ContextRefs    []string // heap item IDs
	ActiveTemplate string
	Scratch        map[string]string
}

type Stack struct {
	Frames   []StackFrame
	MaxFrame int
}

// v0: single “attention surface”
type Runtime struct {
	Heap       *Heap
	Goals      []Goal
	Stack      Stack
	Sequencer  *Sequencer
	Builder    *StackBuilder
	Evaluator  *Evaluator
	Committer  *Committer
	Host       HostAdapter
	CycleCount int

	// simple “stuck” detection
	LastBestScore float64
	StallCount    int
}

// HostAdapter: attachable boundary (sense/act)
type HostAdapter interface {
	Observe() Observation
	Act(actions []Proposal)
}

//
// --------------------------- Utilities ---------------------------
//

func stableID(parts ...string) string {
	h := sha1.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func tokenize(s string) []string {
	s = strings.ToLower(s)
	// cheap tokenization; upgrade later
	repl := strings.NewReplacer(".", " ", ",", " ", ":", " ", ";", " ", "(", " ", ")", " ", "[", " ", "]", " ", "{", " ", "}", " ", "\t", " ", "\n", " ")
	s = repl.Replace(s)
	parts := strings.Fields(s)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) < 2 {
			continue
		}
		out = append(out, p)
	}
	return out
}

func jaccard(a, b []string) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1.0
	}
	setA := map[string]bool{}
	for _, x := range a {
		setA[x] = true
	}
	inter := 0
	union := len(setA)
	setB := map[string]bool{}
	for _, y := range b {
		setB[y] = true
		if setA[y] {
			inter++
		} else {
			union++
		}
	}
	// account for duplicates in B already handled via setB
	_ = setB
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

//
// --------------------------- Heap ---------------------------
//

func NewHeap(maxItems int) *Heap {
	return &Heap{
		Items:    map[string]*HeapItem{},
		MaxItems: maxItems,
	}
}

func (h *Heap) Put(item *HeapItem) {
	if item.ID == "" {
		item.ID = stableID(string(item.Type), item.Title, item.Text)
	}
	now := time.Now()
	if item.CreatedAt.IsZero() {
		item.CreatedAt = now
	}
	item.AccessAt = now
	h.Items[item.ID] = item
	h.evictIfNeeded()
}

func (h *Heap) Get(id string) *HeapItem {
	it := h.Items[id]
	if it != nil {
		it.AccessAt = time.Now()
	}
	return it
}

func (h *Heap) evictIfNeeded() {
	if h.MaxItems <= 0 {
		return
	}
	if len(h.Items) <= h.MaxItems {
		return
	}
	// Evict least useful by: low importance + old access
	type kv struct {
		id    string
		score float64
	}
	now := time.Now()
	all := make([]kv, 0, len(h.Items))
	for id, it := range h.Items {
		age := now.Sub(it.AccessAt).Seconds()
		ageNorm := math.Tanh(age / 3600.0) // saturates after ~1h; tweak later
		// low score => evict sooner
		score := 0.7*it.Importance + 0.3*(1.0-ageNorm)
		all = append(all, kv{id: id, score: score})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].score < all[j].score }) // ascending
	over := len(h.Items) - h.MaxItems
	for i := 0; i < over && i < len(all); i++ {
		delete(h.Items, all[i].id)
	}
}

//
// --------------------------- Stack Builder (Retrieval + MMR) ---------------------------
//
// v0 retrieval strategy (cheap, no external DB):
// - lexical relevance: overlap(goal+obs tokens, item tokens)
// - recency boost
// - importance boost
// - diversity via MMR (approx) to avoid duplicates
//

type StackBuilder struct {
	TopKCandidates int
	MMRLambda      float64 // [0..1], higher => relevance; lower => diversity
}

type scoredItem struct {
	ID          string
	Relevance   float64
	FinalScore  float64
	TokenVector []string
}

func (sb *StackBuilder) BuildStack(heap *Heap, obs Observation, goals []Goal, maxFrames int) Stack {
	stack := Stack{Frames: []StackFrame{}, MaxFrame: maxFrames}

	if maxFrames <= 0 {
		return stack
	}

	goal := pickTopGoal(goals)
	goalTokens := tokenize(goal.Description + " " + goal.SuccessHint)
	obsTokens := tokenize(obs.Raw)
	queryTokens := append(goalTokens, obsTokens...)

	// 1) Score all heap items
	cands := make([]scoredItem, 0, len(heap.Items))
	now := time.Now()
	for id, it := range heap.Items {
		itTokens := tokenize(it.Title + " " + it.Text + " " + strings.Join(it.Tags, " "))
		rel := lexicalOverlapScore(queryTokens, itTokens) // [0..1] approx
		rec := recencyScore(now, it.AccessAt)             // [0..1]
		imp := clamp01(it.Importance)

		// weights tuned for v0; adjust later
		base := 0.55*rel + 0.25*rec + 0.20*imp
		cands = append(cands, scoredItem{ID: id, Relevance: rel, FinalScore: base, TokenVector: itTokens})
	}

	// 2) Take top candidates by base score
	sort.Slice(cands, func(i, j int) bool { return cands[i].FinalScore > cands[j].FinalScore })
	if sb.TopKCandidates > 0 && len(cands) > sb.TopKCandidates {
		cands = cands[:sb.TopKCandidates]
	}

	// 3) MMR selection for diversity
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
		if bestIdx < 0 {
			break
		}
		selected = append(selected, cands[bestIdx])
		// remove
		cands = append(cands[:bestIdx], cands[bestIdx+1:]...)
	}

	// 4) Pack into a single frame (v0). Later: multiple frames per subgoal.
	ctxRefs := make([]string, 0, len(selected))
	for _, s := range selected {
		ctxRefs = append(ctxRefs, s.ID)
	}

	frame := StackFrame{
		GoalRef:        goal.ID,
		ObservationRef: stableID("obs", obs.Raw, obs.Timestamp.String()),
		ContextRefs:    ctxRefs,
		ActiveTemplate: "", // filled by sequencer
		Scratch:        map[string]string{},
	}
	stack.Frames = append(stack.Frames, frame)
	return stack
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
	den := math.Max(10.0, float64(len(q))) // avoid huge scores for tiny queries
	return clamp01(float64(hit) / den)
}

func recencyScore(now, t time.Time) float64 {
	if t.IsZero() {
		return 0
	}
	age := now.Sub(t).Seconds()
	// half-life ~ 30 minutes
	return math.Exp(-age / (30 * 60))
}

func pickTopGoal(goals []Goal) Goal {
	if len(goals) == 0 {
		return Goal{ID: "g0", Description: "No goal set", SuccessHint: "", Priority: 0.1}
	}
	best := goals[0]
	for _, g := range goals[1:] {
		if g.Priority > best.Priority {
			best = g
		}
	}
	return best
}

//
// --------------------------- Sequencer (2 Templates) ---------------------------
//
// The sequencer here is not “sequencing random values”.
// It sequences OPERATIONS in the cycle (retrieve/refine/plan/act/verify/commit)
// and uses an entropy budget to switch between:
//  - OrderedExecuteVerify (low entropy, narrow)
//  - ChaoticExpandRetrieve (higher entropy, broad/diverse)
//

type TemplateID string

const (
	TemplateOrdered TemplateID = "ordered_execute_verify"
	TemplateChaotic TemplateID = "chaotic_expand_retrieve"
)

type Sequencer struct {
	Rand *rand.Rand

	// switching knobs
	StallThreshold int     // how many stalled cycles before chaos
	LowConfThresh  float64 // confidence below which we explore
}

func (s *Sequencer) ChooseTemplate(stallCount int, lastCycleConfidence float64) TemplateID {
	if stallCount >= s.StallThreshold || lastCycleConfidence < s.LowConfThresh {
		return TemplateChaotic
	}
	return TemplateOrdered
}

func (s *Sequencer) Step(template TemplateID, heap *Heap, stack *Stack, obs Observation, goals []Goal) []Proposal {
	if len(stack.Frames) == 0 {
		return []Proposal{{Type: PropRetrieve, Title: "No stack frames", Details: "Nothing to do", Confidence: 0.2, EntropyCost: 0.0}}
	}
	// annotate active template
	stack.Frames[0].ActiveTemplate = string(template)

	switch template {
	case TemplateChaotic:
		return s.chaoticExpandRetrieve(heap, stack, obs, goals)
	default:
		return s.orderedExecuteVerify(heap, stack, obs, goals)
	}
}

// Template 1: OrderedExecuteVerify
// - Generate a short plan from current stack context
// - Propose a concrete action
// - Propose a verification step
func (s *Sequencer) orderedExecuteVerify(heap *Heap, stack *Stack, obs Observation, goals []Goal) []Proposal {
	goal := pickTopGoal(goals)
	ctx := summarizeContext(heap, stack.Frames[0].ContextRefs, 600)

	plan := fmt.Sprintf("Plan (ordered):\n1) Interpret observation\n2) Use relevant skills/facts\n3) Take smallest safe action\n4) Verify against goal hint\n\nGoal: %s\nObs: %s\nContext: %s",
		goal.Description, obs.Raw, ctx)

	action := Proposal{
		Type:        PropAction,
		Title:       "Execute minimal next step",
		Details:     orderedActionFromContext(goal, obs, ctx),
		Confidence:  0.75,
		EntropyCost: 0.05,
	}

	verify := Proposal{
		Type:        PropVerify,
		Title:       "Verify progress",
		Details:     orderedVerifyFromGoal(goal),
		Confidence:  0.70,
		EntropyCost: 0.02,
	}

	commit := Proposal{
		Type:        PropCommit,
		Title:       "Commit useful trace",
		Details:     "Store the plan + result summary as a trace in heap (compressed).",
		Confidence:  0.70,
		EntropyCost: 0.02,
	}

	return []Proposal{
		{Type: PropPlan, Title: "Ordered plan", Details: plan, Confidence: 0.80, EntropyCost: 0.05},
		action,
		verify,
		commit,
	}
}

// Template 2: ChaoticExpandRetrieve
// - Increase retrieval breadth (controlled entropy)
// - Propose “surprising” context expansions
// - Propose small probes rather than big actions
func (s *Sequencer) chaoticExpandRetrieve(heap *Heap, stack *Stack, obs Observation, goals []Goal) []Proposal {
	goal := pickTopGoal(goals)
	frame := &stack.Frames[0]

	// Expand: sample additional heap items (diverse types), not necessarily top-ranked
	extras := sampleDiverseHeap(heap, 6, s.Rand)
	for _, id := range extras {
		frame.ContextRefs = append(frame.ContextRefs, id)
	}
	frame.ContextRefs = unique(frame.ContextRefs)

	ctx := summarizeContext(heap, frame.ContextRefs, 600)

	retrieve := Proposal{
		Type:        PropRetrieve,
		Title:       "Expand context (chaotic)",
		Details:     "Broaden context: pull diverse skills/traces/facts; look for surprising links.",
		Confidence:  0.45,
		EntropyCost: 0.35,
	}

	probe := Proposal{
		Type:        PropAction,
		Title:       "Run a small probe",
		Details:     chaoticProbeAction(goal, obs, ctx),
		Confidence:  0.45,
		EntropyCost: 0.35,
	}

	verify := Proposal{
		Type:        PropVerify,
		Title:       "Check if uncertainty decreased",
		Details:     "Did the probe produce a clearer error, signal, or new constraint? If yes, return to ordered.",
		Confidence:  0.50,
		EntropyCost: 0.10,
	}

	commit := Proposal{
		Type:        PropCommit,
		Title:       "Commit discoveries",
		Details:     "Store any new constraints, errors, or surprising links as facts/traces.",
		Confidence:  0.60,
		EntropyCost: 0.10,
	}

	return []Proposal{
		retrieve,
		{Type: PropPlan, Title: "step (chaotic)", Details: fmt.Sprintf("Goal: %s\nObs: %s\nExpanded Context: %s", goal.Description, obs.Raw, ctx), Confidence: 0.50, EntropyCost: 0.30},
		probe,
		verify,
		commit,
	}
}

func summarizeContext(heap *Heap, ids []string, maxChars int) string {
	var b strings.Builder
	chars := 0
	for _, id := range ids {
		it := heap.Get(id)
		if it == nil {
			continue
		}
		line := fmt.Sprintf("[%s:%s] %s — %s\n", it.Type, it.ID, it.Title, trim(it.Text, 140))
		if chars+len(line) > maxChars {
			break
		}
		b.WriteString(line)
		chars += len(line)
	}
	if b.Len() == 0 {
		return "(empty)"
	}
	return b.String()
}

func trim(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n]) + "…"
}

func orderedActionFromContext(goal Goal, obs Observation, ctx string) string {
	// v0 heuristic; in a real domain adapter, this becomes tool calls.
	if strings.Contains(strings.ToLower(obs.Raw), "error") || strings.Contains(strings.ToLower(obs.Raw), "failed") {
		return "Take the most direct fix step suggested by recent traces/skills. If none, extract the exact error string and search heap for it."
	}
	if goal.SuccessHint != "" {
		return fmt.Sprintf("Perform the next smallest step that moves toward: %q. Use relevant skills from context.", goal.SuccessHint)
	}
	return "Perform the smallest reversible step based on observation; log outcome."
}

func orderedVerifyFromGoal(goal Goal) string {
	if goal.SuccessHint == "" {
		return "Verify against goal progress metric (tests pass, expected output matches, or user confirmation)."
	}
	return fmt.Sprintf("Verify whether output/state matches success hint: %q (or closer than before).", goal.SuccessHint)
}

func chaoticProbeAction(goal Goal, obs Observation, ctx string) string {
	// Probes reduce uncertainty rather than “solve”
	if strings.Contains(strings.ToLower(obs.Raw), "error") {
		return "Probe: isolate the failing component. Reproduce error minimally; capture exact stack trace / message; store as trace."
	}
	return "Probe: ask 1 targeted question to the environment (e.g., list files / print config / inspect state) to reduce uncertainty."
}

func sampleDiverseHeap(heap *Heap, n int, r *rand.Rand) []string {
	// pick a few items from different types, slightly biased to traces + skills
	typeBuckets := map[HeapItemType][]string{}
	for id, it := range heap.Items {
		typeBuckets[it.Type] = append(typeBuckets[it.Type], id)
	}
	order := []HeapItemType{ItemTrace, ItemSkill, ItemFact, ItemGoal, ItemTemplate}
	out := []string{}
	for _, t := range order {
		ids := typeBuckets[t]
		if len(ids) == 0 {
			continue
		}
		// random pick one
		out = append(out, ids[r.Intn(len(ids))])
		if len(out) >= n {
			break
		}
	}
	// fill remainder randomly
	all := make([]string, 0, len(heap.Items))
	for id := range heap.Items {
		all = append(all, id)
	}
	for len(out) < n && len(all) > 0 {
		out = append(out, all[r.Intn(len(all))])
		if len(out) >= n {
			break
		}
	}
	return unique(out)
}

func unique(ids []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// --------------------------- Evaluator + Committer ---------------------------
//
// v0 evaluator:
//   - scores proposals by:
//     (goal_progress proxy) + (epistemic proxy) - (risk proxy) - (entropy cost a bit)
//
// In v0, these are heuristics.
// Later, you can learn weights from outcomes.
type Evaluator struct {
	// weights
	WGoal     float64
	WEpistem  float64
	WRisk     float64
	WEntropy  float64
	LastConf  float64 // used by template switch
	LastScore float64
}

func (e *Evaluator) Score(proposals []Proposal, goal Goal, obs Observation) (ranked []Proposal, bestScore float64, bestConf float64) {
	type ps struct {
		p     Proposal
		score float64
	}
	all := make([]ps, 0, len(proposals))
	for _, p := range proposals {
		goalScore := goalProgressProxy(p, goal)
		epiScore := epistemicValueProxy(p, obs)
		risk := riskProxy(p)
		score := e.WGoal*goalScore + e.WEpistem*epiScore - e.WRisk*risk - e.WEntropy*p.EntropyCost
		all = append(all, ps{p: p, score: score})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].score > all[j].score })
	ranked = make([]Proposal, 0, len(all))
	for _, x := range all {
		ranked = append(ranked, x.p)
	}
	if len(all) > 0 {
		bestScore = all[0].score
		bestConf = clamp01(all[0].p.Confidence)
	} else {
		bestScore, bestConf = 0, 0.2
	}
	e.LastScore = bestScore
	e.LastConf = bestConf
	return ranked, bestScore, bestConf
}

func goalProgressProxy(p Proposal, g Goal) float64 {
	// simple text match proxy (v0)
	s := strings.ToLower(p.Title + " " + p.Details)
	h := strings.ToLower(g.SuccessHint + " " + g.Description)
	if g.SuccessHint != "" && strings.Contains(s, strings.ToLower(g.SuccessHint)) {
		return 1.0
	}
	// token overlap
	q := tokenize(h)
	d := tokenize(s)
	return lexicalOverlapScore(q, d)
}

func epistemicValueProxy(p Proposal, obs Observation) float64 {
	// retrieve/verify/probe are epistemic
	switch p.Type {
	case PropRetrieve, PropVerify:
		return 0.9
	case PropPlan:
		return 0.5
	case PropAction:
		// if it says “probe”, boost
		if strings.Contains(strings.ToLower(p.Title+p.Details), "probe") {
			return 0.8
		}
		return 0.4
	case PropCommit:
		return 0.6
	default:
		return 0.3
	}
}

func riskProxy(p Proposal) float64 {
	// actions are riskier, commits/plans are safe
	switch p.Type {
	case PropAction:
		return 0.6 + 0.4*p.EntropyCost
	case PropRetrieve:
		return 0.2
	case PropVerify:
		return 0.2
	case PropCommit:
		return 0.1
	case PropPlan:
		return 0.1
	default:
		return 0.3
	}
}

type Committer struct{}

func (c *Committer) Commit(heap *Heap, goal Goal, obs Observation, chosen []Proposal) {
	// v0: commit a compressed trace each cycle
	var b strings.Builder
	b.WriteString("GOAL: " + goal.Description + "\n")
	b.WriteString("OBS: " + obs.Raw + "\n")
	b.WriteString("CHOSEN:\n")
	for i := 0; i < len(chosen) && i < 3; i++ {
		b.WriteString(fmt.Sprintf("- %s: %s\n", chosen[i].Type, trim(chosen[i].Title+" — "+chosen[i].Details, 220)))
	}
	heap.Put(&HeapItem{
		Type:       ItemTrace,
		Title:      fmt.Sprintf("cycle-trace %s", time.Now().Format("15:04:05")),
		Text:       b.String(),
		Tags:       []string{"trace", "cycle"},
		Importance: 0.35,
	})
}

//
// --------------------------- Host Adapter (CLI demo) ---------------------------
//

type CLIHost struct {
	In *bufio.Reader
}

func (h *CLIHost) Observe() Observation {
	fmt.Print("\nobs> ")
	line, _ := h.In.ReadString('\n')
	line = strings.TrimSpace(line)
	return Observation{Raw: line, Timestamp: time.Now()}
}

func (h *CLIHost) Act(actions []Proposal) {
	fmt.Println("\n--- actions (top) ---")
	for i := 0; i < len(actions) && i < 3; i++ {
		fmt.Printf("%d) [%s] %s\n   %s\n", i+1, actions[i].Type, actions[i].Title, actions[i].Details)
	}
	fmt.Println("---------------------")
}

//
// --------------------------- Runtime Loop ---------------------------
//

func (rt *Runtime) Tick() {
	rt.CycleCount++

	obs := rt.Host.Observe()
	goal := pickTopGoal(rt.Goals)

	// 1) Build stack (fixed size) from heap members
	rt.Stack = rt.Builder.BuildStack(rt.Heap, obs, rt.Goals, rt.Stack.MaxFrame)

	// 2) Choose template based on stall + confidence
	template := rt.Sequencer.ChooseTemplate(rt.StallCount, rt.Evaluator.LastConf)

	// 3) Sequencer proposes operations/actions
	proposals := rt.Sequencer.Step(template, rt.Heap, &rt.Stack, obs, rt.Goals)

	// 4) Evaluate proposals
	ranked, bestScore, bestConf := rt.Evaluator.Score(proposals, goal, obs)

	// update stall detection
	if bestScore <= rt.LastBestScore+0.01 { // tiny improvement threshold
		rt.StallCount++
	} else {
		rt.StallCount = 0
	}
	rt.LastBestScore = math.Max(rt.LastBestScore, bestScore)

	// 5) Commit trace (heap) and act (host)
	rt.Committer.Commit(rt.Heap, goal, obs, ranked)
	rt.Host.Act(ranked)

	// 6) Flush stack (cycle boundary)
	rt.Stack.Frames = nil

	fmt.Printf("\ncycle=%d template=%s bestScore=%.3f bestConf=%.2f stall=%d heap=%d\n",
		rt.CycleCount, template, bestScore, bestConf, rt.StallCount, len(rt.Heap.Items))
}

//
// --------------------------- Seed Heap ---------------------------
//

func seedHeap(h *Heap) {
	now := time.Now()

	// Templates stored in heap (for transparency / future editing)
	h.Put(&HeapItem{
		Type:       ItemTemplate,
		Title:      "OrderedExecuteVerify",
		Text:       "Low entropy: narrow retrieval, greedy next-step action, explicit verification, commit trace.",
		Tags:       []string{"template", "ordered"},
		Importance: 0.7,
		CreatedAt:  now,
	})
	h.Put(&HeapItem{
		Type:       ItemTemplate,
		Title:      "ChaoticExpandRetrieve",
		Text:       "Higher entropy: broaden context diversity, propose probes, reduce uncertainty, then return to ordered.",
		Tags:       []string{"template", "chaotic"},
		Importance: 0.7,
		CreatedAt:  now,
	})

	// Some skills/facts (replace with your domain)
	h.Put(&HeapItem{
		Type:       ItemSkill,
		Title:      "Debug loop",
		Text:       "Reproduce -> isolate -> inspect logs -> minimal change -> rerun -> verify -> commit trace.",
		Tags:       []string{"skill", "debug"},
		Importance: 0.8,
		CreatedAt:  now,
	})
	h.Put(&HeapItem{
		Type:       ItemSkill,
		Title:      "Probe commands (CLI)",
		Text:       "ls, cat, grep, head, tail, go test ./..., go vet, go test -run TestName -v",
		Tags:       []string{"skill", "probe", "cli"},
		Importance: 0.65,
		CreatedAt:  now,
	})
	h.Put(&HeapItem{
		Type:       ItemFact,
		Title:      "Stack discipline",
		Text:       "Stack is fixed-size working set. Fill from heap. Operate. Commit result. Flush each cycle.",
		Tags:       []string{"fact", "architecture"},
		Importance: 0.6,
		CreatedAt:  now,
	})
}

//
// --------------------------- Main ---------------------------
//

func main() {
	r := rand.New(rand.NewSource(time.Now().UnixNano()))

	heap := NewHeap(300)
	seedHeap(heap)

	rt := &Runtime{
		Heap: heap,
		Goals: []Goal{
			{
				ID:          "g1",
				Description: "Help solve tasks by cycling: build context, propose next step, verify, and commit learning.",
				SuccessHint: "verify",
				Priority:    1.0,
			},
		},
		Stack: Stack{MaxFrame: 16},

		Sequencer: &Sequencer{
			Rand:           r,
			StallThreshold: 2,
			LowConfThresh:  0.45,
		},
		Builder: &StackBuilder{
			TopKCandidates: 60,
			MMRLambda:      0.75,
		},
		Evaluator: &Evaluator{
			WGoal:    0.55,
			WEpistem: 0.35,
			WRisk:    0.25,
			WEntropy: 0.15,
		},
		Committer: &Committer{},
		Host:      &CLIHost{In: bufio.NewReader(os.Stdin)},
	}

	fmt.Println("ARXAviT v0 (Go). Type an observation each cycle. Example: 'error: tests failing in parser' or 'need to implement feature X'")
	for {
		rt.Tick()
	}
}
