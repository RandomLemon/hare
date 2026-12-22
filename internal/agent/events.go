package agent

import (
	"github.com/RandomLemon/hare/internal/llm"
	"github.com/RandomLemon/hare/internal/session"
)

// EventType identifies the kind of event emitted by the agent.
type EventType int

const (
	EventEntry EventType = iota // Entry != nil: an entry appended to the session
	EventTextDelta
	EventReasoningDelta
	EventToolStart
	EventToolProgress
	EventCompactionStart
	EventUsage
	EventNotice
)

// Event is a notification emitted during a turn or compaction.
type Event struct {
	Type       EventType
	Entry      *session.Entry
	Delta      string
	ToolCallID string
	ToolName   string
	ToolArgs   string
	Chunk      string
	Usage      *llm.Usage
	Text       string
}
