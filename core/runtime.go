package core

import (
	"fmt"
	"math"
)

type StackBuilder interface {
	BuildStack(heap *Heap, obs Observation, goals []Goal, maxFrames int) Stack
}

type Sequencer interface {
	ChooseTemplate(stallCount int, lastCycleConfidence float64) string
	Step(template string, heap *Heap, stack *Stack, obs Observation, goals []Goal) []Proposal
}

type Evaluator interface {
	Score(proposals []Proposal, goal Goal, obs Observation) (ranked []Proposal, bestScore float64, bestConf float64)
	LastConfidence() float64
}

type Committer interface {
	Commit(heap *Heap, goal Goal, obs Observation, chosen []Proposal)
}

type Runtime struct {
	Heap      *Heap
	Goals     []Goal
	Stack     Stack
	Builder   StackBuilder
	Sequencer Sequencer
	Evaluator Evaluator
	Committer Committer
	Host      HostAdapter

	CycleCount    int
	LastBestScore float64
	StallCount    int
}

func PickTopGoal(goals []Goal) Goal {
	if len(goals) == 0 {
		return Goal{ID: "g0", Description: "No goal set", Priority: 0.1}
	}
	best := goals[0]
	for _, g := range goals[1:] {
		if g.Priority > best.Priority {
			best = g
		}
	}
	return best
}

func (rt *Runtime) Tick() {
	rt.CycleCount++

	obs := rt.Host.Observe()
	goal := PickTopGoal(rt.Goals)

	// 1) Build stack (fixed size) from heap members
	rt.Stack = rt.Builder.BuildStack(rt.Heap, obs, rt.Goals, rt.Stack.MaxFrame)

	// 2) Choose template based on stall + confidence
	template := rt.Sequencer.ChooseTemplate(rt.StallCount, rt.Evaluator.LastConfidence())

	// 3) Produce proposals
	proposals := rt.Sequencer.Step(template, rt.Heap, &rt.Stack, obs, rt.Goals)

	// 4) Evaluate proposals
	ranked, bestScore, bestConf := rt.Evaluator.Score(proposals, goal, obs)

	// 5) Stall tracking
	if bestScore <= rt.LastBestScore+0.01 {
		rt.StallCount++
	} else {
		rt.StallCount = 0
	}
	rt.LastBestScore = math.Max(rt.LastBestScore, bestScore)
	_ = bestConf

	// 6) Commit trace
	rt.Committer.Commit(rt.Heap, goal, obs, ranked)

	toolOuts, err := rt.Host.Act(ranked)
	if err != nil {
		rt.Heap.Put(&HeapItem{
			Type:       ItemToolOut,
			Title:      "host_act_error",
			Text:       err.Error(),
			Tags:       []string{"host", "error"},
			Importance: 0.6,
		})
	}

	for _, out := range toolOuts {
		rt.Heap.Put(out)
		fmt.Println("[heap] stored:", out.Title)
	}
}
