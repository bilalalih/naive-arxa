package toolhost

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/bilalalih/arxavit/core"
)

// ToolHost wraps a HostAdapter: it observes through the inner adapter,
// but intercepts tool-call proposals and executes them safely.
type ToolHost struct {
	Inner core.HostAdapter

	Timeout time.Duration

	// Allowlist maps tool name -> command template
	// ToolArgs from proposal are appended after template args.
	Allowlist map[string]CmdSpec
}

type CmdSpec struct {
	Bin  string
	Args []string // fixed args
}

func New(inner core.HostAdapter) *ToolHost {
	return &ToolHost{
		Inner:   inner,
		Timeout: 20 * time.Second,
		Allowlist: map[string]CmdSpec{
			"ls":      {Bin: "ls", Args: nil},
			"cat":     {Bin: "cat", Args: nil},
			"grep":    {Bin: "grep", Args: nil},
			"go_test": {Bin: "go", Args: []string{"test"}},
			"go_vet":  {Bin: "go", Args: []string{"vet"}},
		},
	}
}

func (t *ToolHost) Observe() core.Observation {
	return t.Inner.Observe()
}

func (t *ToolHost) Act(actions []core.Proposal) ([]*core.HeapItem, error) {
	// Let inner adapter display proposals (optional)
	_, _ = t.Inner.Act(actions)

	outs := []*core.HeapItem{}
	for _, p := range actions {
		if p.Type != core.PropToolCall {
			continue
		}
		item, err := t.runTool(p.ToolName, p.ToolArgs)
		if err != nil {
			outs = append(outs, &core.HeapItem{
				Type:       core.ItemToolOut,
				Title:      fmt.Sprintf("tool_error: %s", p.ToolName),
				Text:       err.Error(),
				Tags:       []string{"tool", "error", p.ToolName},
				Importance: 0.55,
			})
			continue
		}
		outs = append(outs, item)
	}
	return outs, nil
}

func (t *ToolHost) runTool(toolName string, args []string) (*core.HeapItem, error) {
	spec, ok := t.Allowlist[toolName]
	if !ok {
		return nil, fmt.Errorf("tool %q not allowed", toolName)
	}

	// Basic argument sanitization (v0)
	// You can tighten this further by tool-specific validation.
	for _, a := range args {
		if strings.Contains(a, "..") {
			return nil, errors.New("refusing args containing '..' (path traversal guard)")
		}
		if strings.ContainsAny(a, ";|&`$") {
			return nil, errors.New("refusing suspicious shell metacharacters")
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), t.Timeout)
	defer cancel()

	cmdArgs := append([]string{}, spec.Args...)
	cmdArgs = append(cmdArgs, args...)

	cmd := exec.CommandContext(ctx, spec.Bin, cmdArgs...)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("tool %q timed out after %s", toolName, t.Timeout)
	}

	outText := ""
	if stdout.Len() > 0 {
		outText += "STDOUT:\n" + stdout.String()
	}
	if stderr.Len() > 0 {
		if outText != "" {
			outText += "\n"
		}
		outText += "STDERR:\n" + stderr.String()
	}
	if outText == "" {
		outText = "(no output)"
	}

	imp := 0.35
	if err != nil {
		imp = 0.60
		outText = fmt.Sprintf("exit error: %v\n\n%s", err, outText)
	}

	return &core.HeapItem{
		Type:       core.ItemToolOut,
		Title:      fmt.Sprintf("tool_output: %s %v", toolName, cmdArgs),
		Text:       outText,
		Tags:       []string{"tool", "output", toolName},
		Importance: imp,
	}, nil
}
