package core

import "time"

type HeapItemType string

const (
	ItemFact     HeapItemType = "fact"
	ItemSkill    HeapItemType = "skill"
	ItemTemplate HeapItemType = "template"
	ItemTrace    HeapItemType = "trace"
	ItemGoal     HeapItemType = "goal"
	ItemToolOut  HeapItemType = "tool_output"
)

type HeapItem struct {
	ID         string
	Type       HeapItemType
	Title      string
	Text       string
	Tags       []string
	Importance float64
	CreatedAt  time.Time
	AccessAt   time.Time
}

type Goal struct {
	ID          string
	Description string
	SuccessHint string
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
	PropToolCall ProposalType = "tool_call"
)

type Proposal struct {
	Type        ProposalType
	Title       string
	Details     string
	Confidence  float64
	EntropyCost float64

	// Optional tool call fields (used by ToolHost adapter)
	ToolName string
	ToolArgs []string
}

type StackFrame struct {
	GoalRef        string
	ObservationRef string
	ContextRefs    []string // heap IDs
	ActiveTemplate string
	Scratch        map[string]string
}

type Stack struct {
	Frames   []StackFrame
	MaxFrame int
}

type HostAdapter interface {
	Observe() Observation
	Act(actions []Proposal) (toolOutputs []*HeapItem, err error)
}
