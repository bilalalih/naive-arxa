package modules

import (
	"fmt"
	"strings"
	"time"

	"github.com/bilalalih/naive_arva/core"
)

type Committer struct{}

func (c *Committer) Commit(heap *core.Heap, goal core.Goal, obs core.Observation, chosen []core.Proposal) {
	var b strings.Builder
	b.WriteString("GOAL: " + goal.Description + "\n")
	b.WriteString("OBS: " + obs.Raw + "\n")
	b.WriteString("TOP:\n")
	for i := 0; i < len(chosen) && i < 3; i++ {
		b.WriteString(fmt.Sprintf("- %s: %s\n", chosen[i].Type, trim(chosen[i].Title+" — "+chosen[i].Details, 240)))
	}
	heap.Put(&core.HeapItem{
		Type:       core.ItemTrace,
		Title:      "cycle-trace " + time.Now().Format("15:04:05"),
		Text:       b.String(),
		Tags:       []string{"trace", "cycle"},
		Importance: 0.35,
	})
}
