package main

import (
	"fmt"
	"math/rand"
	"time"

	"github.com/bilalalih/naive_arva/adapters/cli"
	"github.com/bilalalih/naive_arva/adapters/toolhost"
	"github.com/bilalalih/naive_arva/core"
	"github.com/bilalalih/naive_arva/modules"
)

func seedHeap(h *core.Heap) {
	now := time.Now()

	h.Put(&core.HeapItem{
		Type:       core.ItemTemplate,
		Title:      "OrderedExecuteVerify",
		Text:       "Low entropy: narrow retrieval; minimal tool call; verify; commit.",
		Tags:       []string{"template", "ordered"},
		Importance: 0.7,
		CreatedAt:  now,
	})
	h.Put(&core.HeapItem{
		Type:       core.ItemTemplate,
		Title:      "ChaoticExpandRetrieve",
		Text:       "Higher entropy: broaden retrieval; probe; reduce uncertainty; then return to ordered.",
		Tags:       []string{"template", "chaotic"},
		Importance: 0.7,
		CreatedAt:  now,
	})

	h.Put(&core.HeapItem{
		Type:       core.ItemSkill,
		Title:      "Debug loop",
		Text:       "Reproduce -> isolate -> inspect logs -> minimal change -> rerun -> verify -> commit trace.",
		Tags:       []string{"skill", "debug"},
		Importance: 0.8,
		CreatedAt:  now,
	})
	h.Put(&core.HeapItem{
		Type:       core.ItemSkill,
		Title:      "Common probes",
		Text:       "ls -la, grep -RIn, cat file, go test ./..., go vet ./...",
		Tags:       []string{"skill", "probe"},
		Importance: 0.65,
		CreatedAt:  now,
	})
	h.Put(&core.HeapItem{
		Type:       core.ItemFact,
		Title:      "Stack discipline",
		Text:       "Fixed stack = attention budget. Fill from heap. Operate. Commit. Flush per cycle.",
		Tags:       []string{"fact", "architecture"},
		Importance: 0.6,
		CreatedAt:  now,
	})
}

func main() {
	heap := core.NewHeap(400)
	seedHeap(heap)

	r := rand.New(rand.NewSource(time.Now().UnixNano()))

	sb := &modules.StackBuilder{
		TopKCandidates: 60,
		MMRLambda:      0.75,
	}
	seq := &modules.Sequencer{
		Rand:          r,
		StallThresh:   2,
		LowConfThresh: 0.45,
	}
	eval := &modules.Evaluator{
		WGoal:    0.55,
		WEpistem: 0.35,
		WRisk:    0.25,
		WEntropy: 0.15,
	}
	commit := &modules.Committer{}

	// Compose adapters:
	// CLI prints proposals; ToolHost executes allowlisted tool calls and returns outputs to heap.
	host := toolhost.New(cli.New())

	rt := &core.Runtime{
		Heap: heap,
		Goals: []core.Goal{
			{
				ID:          "g1",
				Description: "Use cycle-based attention to reduce uncertainty and make progress on tasks.",
				SuccessHint: "tests pass",
				Priority:    1.0,
			},
		},
		Stack:     core.NewStack(16),
		Builder:   sb,
		Sequencer: seq,
		Evaluator: eval,
		Committer: commit,
		Host:      host,
	}

	fmt.Println("ARXAviT v0 packaged. Type an observation each cycle.")
	fmt.Println("Examples: 'error: tests failing', 'need to find TODOs', 'project won't build'")
	for {
		rt.Tick()
		fmt.Printf("\ncycle=%d stall=%d heap=%d\n", rt.CycleCount, rt.StallCount, rt.Heap.Len())
	}
}
