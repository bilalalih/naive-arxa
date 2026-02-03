package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/bilalalih/naive_arva/core"
)

type CLI struct {
	In *bufio.Reader
}

func New() *CLI {
	return &CLI{In: bufio.NewReader(os.Stdin)}
}

func (c *CLI) Observe() core.Observation {
	fmt.Print("\nobs> ")
	line, _ := c.In.ReadString('\n')
	line = strings.TrimSpace(line)
	return core.Observation{Raw: line, Timestamp: time.Now()}
}

// CLI adapter itself does not execute tools.
// It just prints what would be done. You can stack adapters (see ToolHost below).
func (c *CLI) Act(actions []core.Proposal) ([]*core.HeapItem, error) {
	fmt.Println("\n--- top proposals ---")
	for i := 0; i < len(actions) && i < 5; i++ {
		p := actions[i]
		if p.Type == core.PropToolCall {
			fmt.Printf("%d) [%s] %s :: tool=%s args=%v\n   %s\n", i+1, p.Type, p.Title, p.ToolName, p.ToolArgs, p.Details)
		} else {
			fmt.Printf("%d) [%s] %s\n   %s\n", i+1, p.Type, p.Title, p.Details)
		}
	}
	fmt.Println("----------------------")
	return nil, nil
}
